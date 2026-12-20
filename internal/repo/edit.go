package repo

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/dimipaun/pgcut/internal/version"
)

// Init creates schema.pgsql.sql and full/schema-0.0.0.pgsql.sql holding only the init marker.
// It refuses a directory that already has a schema file.
func Init(dir string) error {
	schema := filepath.Join(dir, SchemaFile)
	if _, err := os.Stat(schema); err == nil {
		return fmt.Errorf("%s already exists", schema)
	}
	body := []byte(`create table "` + version.Init.MarkerTable() + `" (id int);` + "\n")
	if err := os.MkdirAll(filepath.Join(dir, FullDir), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, FullDir, "schema-"+version.Init.String()+".pgsql.sql"), body, 0o644); err != nil {
		return err
	}
	return os.WriteFile(schema, body, 0o644)
}

// IsReleased reports whether the declared version already has its full snapshot.
func (r *Repo) IsReleased() bool {
	for _, f := range r.Fulls {
		if f.Version.Compare(r.Declared) == 0 {
			return true
		}
	}
	return false
}

// ErrNotReleased is returned by Bump when the declared version is still unreleased: bumping again would
// skip a version.
var ErrNotReleased = errors.New("the declared version is not released yet")

// Bump rewrites the marker in schema.pgsql.sql to the next version and returns it.
func (r *Repo) Bump() (version.Version, error) {
	if !r.IsReleased() {
		return version.Version{}, fmt.Errorf("%w: %s has no full snapshot", ErrNotReleased, r.Declared)
	}
	body, err := os.ReadFile(r.SchemaPath())
	if err != nil {
		return version.Version{}, err
	}
	next := r.Declared.Next()
	loc := createMarker.FindSubmatchIndex(body)
	// Replace only the version inside the marker name, keeping the statement as written.
	out := append(append(append([]byte{}, body[:loc[2]]...), []byte(next.MarkerTable()[len(version.MarkerPrefix):])...), body[loc[3]:]...)
	if err := os.WriteFile(r.SchemaPath(), out, 0o644); err != nil {
		return version.Version{}, err
	}
	r.Declared = next
	return next, nil
}

// Collapse deletes the history below baseline: every snapshot older than it and every diff that starts
// below it, so baseline becomes the minimum supported version. The history must check clean before and
// after. With dryRun it only returns what it would delete.
func (r *Repo) Collapse(baseline version.Version, dryRun bool) ([]string, error) {
	found := false
	for _, f := range r.Fulls {
		found = found || f.Version.Compare(baseline) == 0
	}
	if !found {
		return nil, fmt.Errorf("no full snapshot for the baseline %s", baseline)
	}
	if errs := r.Check(); len(errs) > 0 {
		return nil, fmt.Errorf("the history does not check clean (run pgcut validate): %w", errors.Join(errs...))
	}
	var paths []string
	for _, f := range r.Fulls {
		if f.Version.Compare(baseline) < 0 {
			paths = append(paths, f.Path)
		}
	}
	for _, d := range r.Diffs {
		if d.From.Compare(baseline) < 0 {
			paths = append(paths, d.Path)
		}
	}
	if dryRun {
		return paths, nil
	}
	for _, p := range paths {
		if err := os.Remove(p); err != nil {
			return nil, err
		}
	}
	after, err := Load(r.Dir)
	if err != nil {
		return paths, err
	}
	if errs := after.Check(); len(errs) > 0 {
		return paths, fmt.Errorf("the history does not check clean after collapsing: %w", errors.Join(errs...))
	}
	*r = *after
	return paths, nil
}
