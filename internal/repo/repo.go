// Package repo reads a pgcut schema directory (FORMAT.md, section 2) and checks its shape.
package repo

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/dimipaun/pgcut/internal/version"
)

const (
	SchemaFile = "schema.pgsql.sql"
	FullDir    = "full"
	DiffDir    = "diff"
)

var (
	fullName = regexp.MustCompile(`^schema-(` + version.Pattern + `)\.pgsql\.sql$`)
	diffName = regexp.MustCompile(`^schema-diff-(` + version.Pattern + `)-(` + version.Pattern + `)\.pgsql\.sql$`)
	// A marker table, quoted, optionally schema-qualified with public.
	createMarker = regexp.MustCompile(`(?i)create\s+table\s+(?:"?public"?\.)?"` + version.MarkerPrefix + `(` + version.Pattern + `)"`)
	dropMarker   = regexp.MustCompile(`(?i)drop\s+table\s+(?:if\s+exists\s+)?(?:"?public"?\.)?"` + version.MarkerPrefix + `(` + version.Pattern + `)"`)
)

type Full struct {
	Version version.Version
	Path    string
	file
}

type Diff struct {
	From, To version.Version
	Path     string
	file
}

// file reads a schema file from wherever the repo was loaded, which need not be the disk Path is on.
type file struct {
	fsys fs.FS
	name string
}

func (f file) Read() ([]byte, error) { return fs.ReadFile(f.fsys, f.name) }

type Repo struct {
	Dir      string
	Declared version.Version // the version schema.pgsql.sql creates
	Fulls    []Full          // ascending
	Diffs    []Diff          // ascending by From
}

func (r *Repo) SchemaPath() string { return filepath.Join(r.Dir, SchemaFile) }

func (r *Repo) FullPath(v version.Version) string {
	return filepath.Join(r.Dir, FullDir, "schema-"+v.String()+".pgsql.sql")
}

func (r *Repo) DiffPath(from, to version.Version) string {
	return filepath.Join(r.Dir, DiffDir, "schema-diff-"+from.String()+"-"+to.String()+".pgsql.sql")
}

// Released is the newest full snapshot below the declared version: what the next diff starts from.
func (r *Repo) Released() (Full, bool) {
	for i := len(r.Fulls) - 1; i >= 0; i-- {
		if r.Fulls[i].Version.Compare(r.Declared) < 0 {
			return r.Fulls[i], true
		}
	}
	return Full{}, false
}

// Load reads the directory layout. It fails only on what makes the directory unreadable;
// Check reports everything else.
func Load(dir string) (*Repo, error) {
	if dir == "" {
		dir = "." // os.DirFS rejects ""
	}
	r, err := load(os.DirFS(dir), dir)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", dir, err)
	}
	return r, nil
}

// LoadFS is Load for a directory that may not be on disk, such as an embed.FS. Only Read works on its
// files: the methods that check or edit the directory need Load.
func LoadFS(fsys fs.FS) (*Repo, error) { return load(fsys, ".") }

func load(fsys fs.FS, dir string) (*Repo, error) {
	r := &Repo{Dir: dir}
	body, err := fs.ReadFile(fsys, SchemaFile)
	if err != nil {
		return nil, err
	}
	ms := createMarker.FindAllSubmatch(body, -1)
	if len(ms) != 1 {
		return nil, fmt.Errorf("%s: want exactly one %s marker table, found %d", SchemaFile, version.MarkerPrefix, len(ms))
	}
	r.Declared = version.MustParse(string(ms[0][1]))

	if err := eachFile(fsys, FullDir, func(name string, f file) {
		if m := fullName.FindStringSubmatch(name); m != nil {
			r.Fulls = append(r.Fulls, Full{version.MustParse(m[1]), filepath.Join(dir, f.name), f})
		}
	}); err != nil {
		return nil, err
	}
	if err := eachFile(fsys, DiffDir, func(name string, f file) {
		if m := diffName.FindStringSubmatch(name); m != nil {
			r.Diffs = append(r.Diffs, Diff{version.MustParse(m[1]), version.MustParse(m[3]), filepath.Join(dir, f.name), f})
		}
	}); err != nil {
		return nil, err
	}
	slices.SortFunc(r.Fulls, func(a, b Full) int { return a.Version.Compare(b.Version) })
	slices.SortFunc(r.Diffs, func(a, b Diff) int {
		if c := a.From.Compare(b.From); c != 0 {
			return c
		}
		return a.To.Compare(b.To)
	})
	return r, nil
}

func eachFile(fsys fs.FS, dir string, fn func(name string, f file)) error {
	entries, err := fs.ReadDir(fsys, dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() {
			fn(e.Name(), file{fsys, dir + "/" + e.Name()})
		}
	}
	return nil
}

// Check returns every structural problem: markers, chain gaps, missing snapshots,
// and a declared schema that drifted from its own snapshot. It does not touch a database.
func (r *Repo) Check() []error {
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }

	fullAt := map[string]Full{}
	for _, f := range r.Fulls {
		fullAt[f.Version.String()] = f
		body, err := os.ReadFile(f.Path)
		if err != nil {
			bad("%v", err)
			continue
		}
		ms := createMarker.FindAllSubmatch(body, -1)
		if len(ms) != 1 || version.MustParse(string(ms[0][1])).Compare(f.Version) != 0 {
			bad("%s: must create exactly the marker for %s", filepath.Base(f.Path), f.Version)
		}
	}

	next := map[string]Diff{}
	for _, d := range r.Diffs {
		name := filepath.Base(d.Path)
		if d.From.Compare(d.To) >= 0 {
			bad("%s: from must be lower than to", name)
			continue
		}
		if prev, dup := next[d.From.String()]; dup {
			bad("%s and %s both start at %s", filepath.Base(prev.Path), name, d.From)
			continue
		}
		next[d.From.String()] = d
		body, err := os.ReadFile(d.Path)
		if err != nil {
			bad("%v", err)
			continue
		}
		if !hasMarker(dropMarker, body, d.From) {
			bad("%s: must drop the marker for %s", name, d.From)
		}
		if !hasMarker(createMarker, body, d.To) {
			bad("%s: must create the marker for %s", name, d.To)
		}
		if _, err := SplitAfterCommit(string(body)); err != nil {
			bad("%s: %v", name, err)
		}
	}

	if len(r.Fulls) == 0 {
		bad("no full snapshots in %s/", FullDir)
		return errs
	}
	for _, d := range r.Diffs {
		if d.From.Compare(r.Fulls[0].Version) < 0 {
			bad("%s starts below the oldest snapshot %s: collapse left it behind", filepath.Base(d.Path), r.Fulls[0].Version)
		}
	}
	// Walk from the oldest snapshot to the declared version; every step needs a diff and a snapshot.
	cur := r.Fulls[0].Version
	for cur.Compare(r.Declared) < 0 {
		d, ok := next[cur.String()]
		if !ok {
			bad("no diff starts at %s", cur)
			break
		}
		cur = d.To
		if _, ok := fullAt[cur.String()]; !ok {
			bad("no full snapshot for %s", cur)
		}
	}
	if cur.Compare(r.Declared) > 0 {
		bad("the diff chain overshoots the declared version %s (reaches %s)", r.Declared, cur)
	}
	if latest, ok := fullAt[r.Declared.String()]; ok {
		a, errA := os.ReadFile(r.SchemaPath())
		b, errB := os.ReadFile(latest.Path)
		if errA == nil && errB == nil && string(a) != string(b) {
			bad("%s differs from %s: cut a release or regenerate the snapshot", SchemaFile, filepath.Base(latest.Path))
		}
	}
	return errs
}

// IsMarkerDrop reports whether a statement drops a version marker table, which every diff must do.
func IsMarkerDrop(stmt string) bool { return dropMarker.MatchString(stmt) }

func hasMarker(re *regexp.Regexp, body []byte, v version.Version) bool {
	for _, m := range re.FindAllSubmatch(body, -1) {
		if version.MustParse(string(m[1])).Compare(v) == 0 {
			return true
		}
	}
	return false
}
