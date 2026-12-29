// Package apply brings a database to a schema directory's declared version, the way every
// runtime does at startup (FORMAT.md, sections 5 and 6). It is the Go twin of pgcut-runtime's
// PgCut.apply: keep the two in step.
package apply

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/dimipaun/pgcut/internal/repo"
	"github.com/dimipaun/pgcut/internal/sqlsplit"
	"github.com/dimipaun/pgcut/internal/version"
)

// LockKey is the advisory lock every runtime and the CLI take, so they exclude each other.
const LockKey int64 = 423746393673

// Result says what Upgrade did. Before is nil for a database that was empty.
type Result struct {
	Before *version.Version
	After  version.Version
}

// Logf receives progress messages.
type Logf func(format string, args ...any)

var concurrentIndex = regexp.MustCompile(`(?is)^create\s+(?:unique\s+)?index\s+concurrently\s+(?:if\s+not\s+exists\s+)?((?:"[^"]+"|[\w$]+)(?:\.(?:"[^"]+"|[\w$]+))?)\s+on\b`)

// Upgrade brings the database behind db to r.Declared, holding the pgcut advisory lock.
func Upgrade(ctx context.Context, db *sql.DB, r *repo.Repo, logf Logf) (Result, error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return Result{}, err
	}
	defer conn.Close()
	if err := lock(ctx, conn, logf); err != nil {
		return Result{}, err
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), "SELECT pg_advisory_unlock($1)", LockKey)
	}()
	return upgradeLocked(ctx, conn, r, logf)
}

// lock polls instead of blocking in pg_advisory_lock: a blocked call is an open transaction, and the
// holder's CREATE INDEX CONCURRENTLY waits for every open transaction to end, so the two would deadlock.
func lock(ctx context.Context, conn *sql.Conn, logf Logf) error {
	sleep := 50 * time.Millisecond
	for logged := false; ; logged = true {
		var ok bool
		if err := conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1)", LockKey).Scan(&ok); err != nil {
			return err
		}
		if ok {
			return nil
		}
		if !logged {
			logf("waiting for another process to finish its schema upgrade")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(sleep):
		}
		sleep = min(sleep*2, time.Second)
	}
}

func upgradeLocked(ctx context.Context, conn *sql.Conn, r *repo.Repo, logf Logf) (Result, error) {
	required := r.Declared
	if err := runPendingAfterCommit(ctx, conn, logf); err != nil {
		return Result{}, err
	}
	current, err := CurrentVersion(ctx, conn)
	if err != nil {
		return Result{}, err
	}
	res := Result{Before: current}
	if current == nil {
		var hasTables bool
		if err := conn.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_class c
			WHERE c.relkind IN ('r', 'p') AND pg_table_is_visible(c.oid)
			AND c.relnamespace <> 'pg_catalog'::regnamespace)`).Scan(&hasTables); err != nil {
			return Result{}, err
		}
		if hasTables {
			return Result{}, fmt.Errorf("the database has tables but no %s marker table", version.MarkerPrefix)
		}
		v, sqlText := version.Init, `CREATE TABLE "`+version.Init.MarkerTable()+`" (id int);`
		for i := len(r.Fulls) - 1; i >= 0; i-- {
			if r.Fulls[i].Version.Compare(required) <= 0 {
				body, err := r.Fulls[i].Read()
				if err != nil {
					return Result{}, err
				}
				v, sqlText = r.Fulls[i].Version, string(body)
				break
			}
		}
		// Check the rest of the way first: a snapshot loaded without its diffs would leave the database stuck.
		if _, _, err := readChain(r, v, required); err != nil {
			return Result{}, err
		}
		logf("empty database: loading the %s schema", v)
		if err := inTx(ctx, conn, func(tx *sql.Tx) error { _, err := tx.ExecContext(ctx, sqlText); return err }); err != nil {
			return Result{}, err
		}
		current = &v
	}

	switch c := current.Compare(required); {
	case c == 0:
		logf("schema is at %s", *current)
		res.After = *current
		return res, nil
	case c > 0:
		logf("the database schema %s is newer than the declared %s; leaving it unchanged", *current, required)
		res.After = *current
		return res, nil
	}
	if len(r.Fulls) > 0 && current.Compare(r.Fulls[0].Version) < 0 {
		return Result{}, fmt.Errorf("the database schema %s is older than the minimum supported %s", *current, r.Fulls[0].Version)
	}

	// Read and check everything before changing anything.
	chain, parts, err := readChain(r, *current, required)
	if err != nil {
		return Result{}, err
	}

	logf("upgrading the schema from %s to %s (%d diffs)", *current, required, len(chain))
	start := 0
	for i := range chain {
		after := parts[i].AfterCommit
		if strings.TrimSpace(after) == "" && i < len(chain)-1 {
			continue
		}
		seg, segParts, last := chain[start:i+1], parts[start:i+1], chain[i]
		err := inTx(ctx, conn, func(tx *sql.Tx) error {
			for k, d := range seg {
				logf("applying %s -> %s", d.From, d.To)
				if _, err := tx.ExecContext(ctx, segParts[k].Main); err != nil {
					return fmt.Errorf("%s -> %s: %w", d.From, d.To, err)
				}
			}
			if strings.TrimSpace(after) != "" {
				return recordPending(ctx, tx, name(last), after)
			}
			return nil
		})
		if err != nil {
			return Result{}, err
		}
		if strings.TrimSpace(after) != "" {
			if err := runAfterCommit(ctx, conn, name(last), after, logf); err != nil {
				return Result{}, err
			}
		}
		start = i + 1
	}
	logf("schema is at %s", required)
	res.After = required
	return res, nil
}

func name(d repo.Diff) string { return d.From.String() + " -> " + d.To.String() }

// readChain reads and checks every diff that takes from to exactly to.
func readChain(r *repo.Repo, from, to version.Version) ([]repo.Diff, []repo.Sections, error) {
	chain, err := Chain(r, from, to)
	if err != nil {
		return nil, nil, err
	}
	parts := make([]repo.Sections, len(chain))
	for i, d := range chain {
		body, err := d.Read()
		if err != nil {
			return nil, nil, err
		}
		if parts[i], err = repo.SplitAfterCommit(string(body)); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", d.Path, err)
		}
	}
	return chain, parts, nil
}

// Chain returns the diffs that take from to exactly to (FORMAT.md, section 4).
func Chain(r *repo.Repo, from, to version.Version) ([]repo.Diff, error) {
	var out []repo.Diff
	at := from
	for _, d := range r.Diffs {
		if d.From.Compare(from) < 0 || d.To.Compare(to) > 0 {
			continue
		}
		if d.From.Compare(at) != 0 {
			return nil, fmt.Errorf("no diff chain from %s to %s: gap at %s (next diff starts at %s)", from, to, at, d.From)
		}
		out = append(out, d)
		at = d.To
	}
	if at.Compare(to) != 0 {
		return nil, fmt.Errorf("no diff chain from %s to %s: it ends at %s", from, to, at)
	}
	return out, nil
}

// CurrentVersion reads the version marker; nil means there is none.
func CurrentVersion(ctx context.Context, conn *sql.Conn) (*version.Version, error) {
	rows, err := conn.QueryContext(ctx, `SELECT c.relname FROM pg_class c
		WHERE c.relkind IN ('r', 'p') AND pg_table_is_visible(c.oid)
		AND c.relname LIKE 'SCHEMA\_VERSION\_\_%'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var markers []string
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			return nil, err
		}
		markers = append(markers, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	switch len(markers) {
	case 0:
		return nil, nil
	case 1:
		v, err := version.Parse(strings.TrimPrefix(markers[0], version.MarkerPrefix))
		if err != nil {
			return nil, err
		}
		return &v, nil
	default:
		return nil, fmt.Errorf("the database has more than one schema version marker: %v", markers)
	}
}

func inTx(ctx context.Context, conn *sql.Conn, fn func(*sql.Tx) error) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	return tx.Commit()
}

func recordPending(ctx context.Context, tx *sql.Tx, diff, statements string) error {
	if _, err := tx.ExecContext(ctx, `CREATE SCHEMA IF NOT EXISTS pgcut;
		CREATE TABLE IF NOT EXISTS pgcut.after_commit (diff text PRIMARY KEY, statements text NOT NULL,
		recorded_at timestamptz NOT NULL DEFAULT now(), done_at timestamptz)`); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO pgcut.after_commit (diff, statements) VALUES ($1, $2)
		ON CONFLICT (diff) DO UPDATE SET statements = EXCLUDED.statements, done_at = NULL`, diff, statements)
	return err
}

func runPendingAfterCommit(ctx context.Context, conn *sql.Conn, logf Logf) error {
	var exists bool
	if err := conn.QueryRowContext(ctx, "SELECT to_regclass('pgcut.after_commit') IS NOT NULL").Scan(&exists); err != nil || !exists {
		return err
	}
	rows, err := conn.QueryContext(ctx, `SELECT diff, statements FROM pgcut.after_commit
		WHERE done_at IS NULL ORDER BY recorded_at, diff`)
	if err != nil {
		return err
	}
	var pending [][2]string
	for rows.Next() {
		var p [2]string
		if err := rows.Scan(&p[0], &p[1]); err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, p := range pending {
		logf("resuming the after-commit part of %s", p[0])
		if err := runAfterCommit(ctx, conn, p[0], p[1], logf); err != nil {
			return err
		}
	}
	return nil
}

// runAfterCommit runs each statement on its own, outside a transaction, then marks the part done.
func runAfterCommit(ctx context.Context, conn *sql.Conn, diff, statements string, logf Logf) error {
	for _, stmt := range sqlsplit.Split(statements) {
		if m := concurrentIndex.FindStringSubmatch(stmt); m != nil {
			if err := dropInvalidIndex(ctx, conn, m[1], logf); err != nil {
				return err
			}
		}
		logf("after commit of %s: %s", diff, strings.SplitN(stmt, "\n", 2)[0])
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("after commit of %s: %w", diff, err)
		}
	}
	_, err := conn.ExecContext(ctx, "UPDATE pgcut.after_commit SET done_at = now() WHERE diff = $1", diff)
	return err
}

// dropInvalidIndex removes the INVALID index a failed concurrent build leaves, which IF NOT EXISTS would skip.
// shortcut: an unqualified name is resolved through search_path, not the table's schema; qualify the index
// name in the diff when the table is outside search_path.
func dropInvalidIndex(ctx context.Context, conn *sql.Conn, index string, logf Logf) error {
	var invalid bool
	err := conn.QueryRowContext(ctx, "SELECT NOT i.indisvalid FROM pg_index i WHERE i.indexrelid = to_regclass($1)", index).Scan(&invalid)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !invalid) {
		return nil
	}
	if err != nil {
		return err
	}
	logf("dropping the invalid index %s left by an earlier failed build", index)
	_, err = conn.ExecContext(ctx, "DROP INDEX CONCURRENTLY IF EXISTS "+index)
	return err
}
