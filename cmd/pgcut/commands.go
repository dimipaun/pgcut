package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"

	"github.com/dimipaun/pgcut/internal/apply"
	"github.com/dimipaun/pgcut/internal/pg"
	"github.com/dimipaun/pgcut/internal/repo"
	"github.com/dimipaun/pgcut/internal/version"
)

func bump(dir string) error {
	r, err := repo.Load(dir)
	if err != nil {
		return err
	}
	from := r.Declared
	next, err := r.Bump()
	if err != nil {
		return err
	}
	fmt.Printf("Declared version: %s -> %s\n", from, next)
	return nil
}

// release is bump (when the declared version is already released), create-diff, and a replay of the new diff.
// Re-running it after editing the schema regenerates the same version instead of skipping one.
func release(ctx context.Context, dir, dsn string) error {
	r, err := repo.Load(dir)
	if err != nil {
		return err
	}
	if r.IsReleased() {
		if err := bump(dir); err != nil {
			return err
		}
	}
	flagged, err := createDiff(ctx, dir, dsn)
	if err != nil {
		return err
	}
	if flagged > 0 {
		fmt.Println("\nResolve the flagged statements, then run: pgcut validate")
		return nil
	}
	fmt.Println()
	return validate(ctx, dir, dsn, "last")
}

func collapse(dir, baseline string, dryRun bool) error {
	if baseline == "" {
		return errors.New("collapse needs -baseline VERSION")
	}
	v, err := version.Parse(baseline)
	if err != nil {
		return err
	}
	r, err := repo.Load(dir)
	if err != nil {
		return err
	}
	paths, err := r.Collapse(v, dryRun)
	verb := "Deleted"
	if dryRun {
		verb = "Would delete"
	}
	for _, p := range paths {
		fmt.Printf("%s %s\n", verb, p)
	}
	if err != nil {
		return err
	}
	fmt.Printf("Minimum supported version: %s (%d files)\n", v, len(paths))
	return nil
}

func requireDB(db string) error {
	if db == "" {
		return errors.New("needs -db NAME")
	}
	return nil
}

// try runs a diff's main part on a real database inside a transaction and rolls it back. The after-commit
// part cannot be tried that way; it is listed instead.
func try(ctx context.Context, dir, dsn, db, diffFile string) error {
	if err := requireDB(db); err != nil {
		return err
	}
	if diffFile == "" {
		r, err := repo.Load(dir)
		if err != nil {
			return err
		}
		if len(r.Diffs) == 0 {
			return errors.New("no diffs to try")
		}
		diffFile = r.Diffs[len(r.Diffs)-1].Path
	}
	body, err := os.ReadFile(diffFile)
	if err != nil {
		return err
	}
	sec, err := repo.SplitAfterCommit(string(body))
	if err != nil {
		return err
	}
	srv, err := pg.Connect(dsn)
	if err != nil {
		return err
	}
	pool := srv.Open(db)
	defer pool.Close()
	tx, err := pool.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, sec.Main); err != nil {
		return fmt.Errorf("%s does not apply to %s: %w", filepath.Base(diffFile), db, err)
	}
	fmt.Printf("%s applies to %s (rolled back)\n", filepath.Base(diffFile), db)
	if strings.TrimSpace(sec.AfterCommit) != "" {
		fmt.Printf("Not tried, runs after commit:\n%s\n", strings.TrimSpace(sec.AfterCommit))
	}
	return nil
}

func upgrade(ctx context.Context, dir, dsn, db string) error {
	if err := requireDB(db); err != nil {
		return err
	}
	r, err := repo.Load(dir)
	if err != nil {
		return err
	}
	srv, err := pg.Connect(dsn)
	if err != nil {
		return err
	}
	pool := srv.Open(db)
	defer pool.Close()
	_, err = apply.Upgrade(ctx, pool, r, func(format string, args ...any) { fmt.Printf(format+"\n", args...) })
	return err
}

// scratch loads the declared schema into a throwaway database, for code generators such as jOOQ that read a
// live schema: generated code then matches schema.pgsql.sql, not whatever a developer database holds.
func scratch(ctx context.Context, dir, dsn string, cmdArgs []string) error {
	r, err := repo.Load(dir)
	if err != nil {
		return err
	}
	srv, err := pg.Connect(dsn)
	if err != nil {
		return err
	}
	schema, err := os.ReadFile(r.SchemaPath())
	if err != nil {
		return err
	}
	db, drop, err := build(ctx, srv, string(schema))
	if err != nil {
		return fmt.Errorf("loading %s: %w", r.SchemaPath(), err)
	}
	defer drop()
	env := append(srv.Env(db), "PGCUT_SCRATCH_DB="+db, "PGCUT_SCRATCH_JDBC_URL="+srv.JDBCURL(db))
	if len(cmdArgs) == 0 {
		fmt.Printf("Scratch database %s at %s (%s); Ctrl-C drops it.\n", db, r.Declared, srv.JDBCURL(db))
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, os.Interrupt)
		<-sig
		return nil
	}
	cmd := exec.CommandContext(ctx, cmdArgs[0], cmdArgs[1:]...)
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", cmdArgs[0], err)
	}
	return nil
}
