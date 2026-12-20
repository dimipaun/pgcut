// Command pgcut cuts and checks PostgreSQL schema releases. See FORMAT.md.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/dimipaun/pgcut/internal/engine"
	"github.com/dimipaun/pgcut/internal/pg"
	"github.com/dimipaun/pgcut/internal/repo"
	"github.com/dimipaun/pgcut/internal/sqlsplit"
)

const usage = `pgcut - declarative schema releases for PostgreSQL

Usage: pgcut <command> [flags]

Commands:
  info          show the declared and the last released version
  create-diff   write the full snapshot of the declared version and the diff to it
                from the last release; flagged statements are marked for review
  validate      check the release history: layout, markers, chain, unresolved
                hazards, and (with a database) that diffs replay to their snapshot

Flags (all commands):
  -dir DIR      schema directory holding schema.pgsql.sql (default ".")
  -dsn DSN      PostgreSQL server for scratch databases (default: PG* environment)

Flags (validate):
  -replay WHAT  which diffs to replay: last, all or none (default "last")

Planned: release, try-diff, apply-diff, collapse, scratch.
`

func main() {
	if len(os.Args) < 2 || os.Args[1] == "-h" || os.Args[1] == "--help" || os.Args[1] == "help" {
		fmt.Print(usage)
		return
	}
	cmd := os.Args[1]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	dir := fs.String("dir", ".", "")
	dsn := fs.String("dsn", "", "")
	replay := fs.String("replay", "last", "")
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	_ = fs.Parse(os.Args[2:])

	ctx := context.Background()
	var err error
	switch cmd {
	case "info":
		err = info(*dir)
	case "create-diff":
		err = createDiff(ctx, *dir, *dsn)
	case "validate":
		err = validate(ctx, *dir, *dsn, *replay)
	default:
		err = fmt.Errorf("unknown command %q (see pgcut help)", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "pgcut:", err)
		os.Exit(1)
	}
}

func info(dir string) error {
	r, err := repo.Load(dir)
	if err != nil {
		return err
	}
	fmt.Println("Declared version:", r.Declared)
	if rel, ok := r.Released(); ok {
		fmt.Println("Released version:", rel.Version)
	} else {
		fmt.Println("Released version: none")
	}
	return nil
}

// Hazards that make a statement wrong to run unreviewed. Lock and performance hazards are
// written as plain comments: every index build has one.
var blocking = map[string]bool{"DELETES_DATA": true, "CORRECTNESS": true}

func createDiff(ctx context.Context, dir, dsn string) error {
	r, err := repo.Load(dir)
	if err != nil {
		return err
	}
	rel, ok := r.Released()
	if !ok {
		return errors.New("no earlier full snapshot to diff from")
	}
	srv, err := pg.Connect(dsn)
	if err != nil {
		return err
	}
	schema, err := os.ReadFile(r.SchemaPath())
	if err != nil {
		return err
	}
	fromSQL, err := os.ReadFile(rel.Path)
	if err != nil {
		return err
	}
	fromDB, dropFrom, err := build(ctx, srv, string(fromSQL))
	if err != nil {
		return fmt.Errorf("loading %s: %w", rel.Path, err)
	}
	defer dropFrom()
	toDB, dropTo, err := build(ctx, srv, string(schema))
	if err != nil {
		return fmt.Errorf("loading %s: %w", r.SchemaPath(), err)
	}
	defer dropTo()

	from, to := srv.Open(fromDB), srv.Open(toDB)
	defer from.Close()
	defer to.Close()
	stmts, err := engine.Diff(ctx, from, to)
	if err != nil {
		return err
	}

	var b strings.Builder
	// The engine may create a SQL function before the tables its body reads.
	b.WriteString("SET LOCAL check_function_bodies = off;\n")
	flagged := 0
	for _, s := range stmts {
		b.WriteString("\n")
		for _, h := range s.Hazards {
			if blocking[h.Type] && !repo.IsMarkerDrop(s.SQL) {
				flagged++
				fmt.Fprintf(&b, "%s%s: %s\n", repo.HazardPrefix, h.Type, oneLine(h.Message))
			} else if h.Type != "HAS_UNTRACKABLE_DEPENDENCIES" && !repo.IsMarkerDrop(s.SQL) {
				fmt.Fprintf(&b, "-- %s: %s\n", h.Type, oneLine(h.Message))
			}
		}
		b.WriteString(strings.TrimRight(s.SQL, "; \n") + ";\n")
	}

	diffPath := r.DiffPath(rel.Version, r.Declared)
	fullPath := r.FullPath(r.Declared)
	if err := os.MkdirAll(dir+"/"+repo.DiffDir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(diffPath, []byte(b.String()), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(fullPath, schema, 0o644); err != nil {
		return err
	}
	fmt.Println("Released version:", rel.Version)
	fmt.Println("Declared version:", r.Declared)
	fmt.Println("Full schema:     ", fullPath)
	fmt.Println("Diff:            ", diffPath)
	if flagged > 0 {
		fmt.Printf("\n%d statement(s) are marked %q: read them, fix the SQL if needed\n"+
			"(a rename comes out as drop plus add), then delete the marker lines.\n", flagged, strings.TrimSpace(repo.HazardPrefix))
	}
	return nil
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// build creates a scratch database and runs sqlText in it.
func build(ctx context.Context, srv *pg.Server, sqlText string) (string, func(), error) {
	db, drop, err := srv.Scratch(ctx)
	if err != nil {
		return "", nil, err
	}
	if err := srv.Exec(ctx, db, sqlText, false); err != nil {
		drop()
		return "", nil, err
	}
	return db, drop, nil
}

// Statements PostgreSQL refuses inside a transaction block; they belong after the after-commit marker.
var nonTx = regexp.MustCompile(`(?is)^((create|drop)\s+(unique\s+)?index\s+concurrently|reindex\b.*\bconcurrently|vacuum\b|(create|drop)\s+database\b|alter\s+system\b)`)

func validate(ctx context.Context, dir, dsn, replay string) error {
	r, err := repo.Load(dir)
	if err != nil {
		return err
	}
	problems := r.Check()
	for _, d := range r.Diffs {
		body, err := os.ReadFile(d.Path)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		name := d.Path[strings.LastIndex(d.Path, "/")+1:]
		for _, h := range repo.UnresolvedHazards(string(body)) {
			problems = append(problems, fmt.Errorf("%s: unresolved %s", name, h))
		}
		if sec, err := repo.SplitAfterCommit(string(body)); err == nil {
			for _, stmt := range sqlsplit.Split(sec.Main) {
				if nonTx.MatchString(stmt) {
					problems = append(problems, fmt.Errorf("%s: %q cannot run in a transaction; move it after %q",
						name, firstLine(stmt), repo.AfterCommitMarker))
				}
			}
		}
	}
	if len(problems) > 0 {
		for _, p := range problems {
			fmt.Fprintln(os.Stderr, p)
		}
		return fmt.Errorf("%d problem(s)", len(problems))
	}
	fmt.Printf("Layout ok: %d snapshots, %d diffs, declared %s\n", len(r.Fulls), len(r.Diffs), r.Declared)

	var toReplay []repo.Diff
	switch replay {
	case "none":
	case "last":
		if len(r.Diffs) > 0 {
			toReplay = r.Diffs[len(r.Diffs)-1:]
		}
	case "all":
		toReplay = r.Diffs
	default:
		return fmt.Errorf("-replay must be last, all or none, not %q", replay)
	}
	if len(toReplay) == 0 {
		return nil
	}
	srv, err := pg.Connect(dsn)
	if err != nil {
		return err
	}
	failed := 0
	for _, d := range toReplay {
		if err := replayDiff(ctx, srv, r, d); err != nil {
			failed++
			fmt.Fprintf(os.Stderr, "%s -> %s: %v\n", d.From, d.To, err)
		} else {
			fmt.Printf("Replay ok: %s -> %s\n", d.From, d.To)
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d diff(s) do not replay to their snapshot", failed, len(toReplay))
	}
	return nil
}

// replayDiff applies a diff to its from-snapshot the way a runtime does, and checks the
// result has exactly the schema of its to-snapshot.
func replayDiff(ctx context.Context, srv *pg.Server, r *repo.Repo, d repo.Diff) error {
	fromSQL, err := os.ReadFile(r.FullPath(d.From))
	if err != nil {
		return err
	}
	toSQL, err := os.ReadFile(r.FullPath(d.To))
	if err != nil {
		return err
	}
	body, err := os.ReadFile(d.Path)
	if err != nil {
		return err
	}
	sec, err := repo.SplitAfterCommit(string(body))
	if err != nil {
		return err
	}

	got, dropGot, err := build(ctx, srv, string(fromSQL))
	if err != nil {
		return fmt.Errorf("loading the from-snapshot: %w", err)
	}
	defer dropGot()
	if err := srv.Exec(ctx, got, sec.Main, true); err != nil {
		return fmt.Errorf("applying the diff: %w", err)
	}
	if strings.TrimSpace(sec.AfterCommit) != "" {
		// psql without -1 sends each statement on its own, in autocommit.
		if err := srv.Exec(ctx, got, sec.AfterCommit, false); err != nil {
			return fmt.Errorf("applying the after-commit part: %w", err)
		}
	}
	want, dropWant, err := build(ctx, srv, string(toSQL))
	if err != nil {
		return fmt.Errorf("loading the to-snapshot: %w", err)
	}
	defer dropWant()

	gotDump, err := canonicalDump(ctx, srv, got)
	if err != nil {
		return err
	}
	wantDump, err := canonicalDump(ctx, srv, want)
	if err != nil {
		return err
	}
	missing, extra := pg.Compare(pg.Normalize(wantDump), pg.Normalize(gotDump))
	if len(missing) == 0 && len(extra) == 0 {
		return nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "the replayed schema differs from the snapshot (%d missing, %d unexpected)", len(missing), len(extra))
	for _, m := range missing {
		fmt.Fprintf(&b, "\n  missing:    %s", firstLine(m))
	}
	for _, e := range extra {
		fmt.Fprintf(&b, "\n  unexpected: %s", firstLine(e))
	}
	return errors.New(b.String())
}

// canonicalDump dumps a database, loads the dump into a scratch database and dumps that. Postgres does not
// deparse every expression to text that deparses back the same way (an IN list in a CHECK, for one), so two
// equal schemas built from differently written SQL can dump differently; after one round trip they do not.
func canonicalDump(ctx context.Context, srv *pg.Server, db string) (string, error) {
	first, err := srv.Dump(ctx, db)
	if err != nil {
		return "", err
	}
	again, drop, err := build(ctx, srv, first)
	if err != nil {
		return "", fmt.Errorf("reloading the dump: %w", err)
	}
	defer drop()
	return srv.Dump(ctx, again)
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i] + " ..."
	}
	return s
}
