package apply

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/dimipaun/pgcut/internal/pg"
	"github.com/dimipaun/pgcut/internal/repo"
)

const basic = "../../testdata/runtime/basic"

// scratch returns a pool on a new empty database. PGCUT_TEST_DSN names the server; without it the test is skipped.
func scratch(t *testing.T) (*pg.Server, string, *sql.DB) {
	t.Helper()
	dsn, ok := os.LookupEnv("PGCUT_TEST_DSN")
	if !ok {
		t.Skip("PGCUT_TEST_DSN is not set")
	}
	srv, err := pg.Connect(dsn)
	if err != nil {
		t.Fatal(err)
	}
	name, drop, err := srv.Scratch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	db := srv.Open(name)
	t.Cleanup(func() { db.Close(); drop() })
	return srv, name, db
}

func load(t *testing.T, srv *pg.Server, db, file string) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(basic, file))
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Exec(context.Background(), db, string(body), false); err != nil {
		t.Fatal(err)
	}
}

func query(t *testing.T, db *sql.DB, q string) string {
	t.Helper()
	var s sql.NullString
	if err := db.QueryRow(q).Scan(&s); err != nil && err != sql.ErrNoRows {
		t.Fatal(err)
	}
	return s.String
}

func marker(t *testing.T, db *sql.DB) string {
	return query(t, db, `SELECT string_agg(relname, ',') FROM pg_class WHERE relname LIKE 'SCHEMA\_VERSION\_\_%'`)
}

func upgrade(t *testing.T, db *sql.DB, dir string) (Result, error) {
	t.Helper()
	r, err := repo.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return Upgrade(context.Background(), db, r, t.Logf)
}

func TestLoadsTheDeclaredSnapshotIntoAnEmptyDatabase(t *testing.T) {
	_, _, db := scratch(t)
	res, err := upgrade(t, db, basic)
	if err != nil {
		t.Fatal(err)
	}
	if res.Before != nil || res.After.String() != "1.0.3" || marker(t, db) != "SCHEMA_VERSION__1_0_3" {
		t.Fatalf("got %+v, marker %s", res, marker(t, db))
	}
}

func TestUpgradesInSegmentsAndRunsTheAfterCommitPart(t *testing.T) {
	srv, name, db := scratch(t)
	load(t, srv, name, "full/schema-1.0.0.pgsql.sql")
	res, err := upgrade(t, db, basic)
	if err != nil {
		t.Fatal(err)
	}
	if res.Before.String() != "1.0.0" || res.After.String() != "1.0.3" || marker(t, db) != "SCHEMA_VERSION__1_0_3" {
		t.Fatalf("got %+v, marker %s", res, marker(t, db))
	}
	if got := query(t, db, `SELECT indisvalid AND indisclustered FROM pg_index WHERE indexrelid = 'idx_orders_created'::regclass`); got != "true" {
		t.Errorf("index valid and clustered: %s", got)
	}
	if got := query(t, db, `SELECT diff FROM pgcut.after_commit WHERE done_at IS NOT NULL`); got != "1.0.1 -> 1.0.2" {
		t.Errorf("after_commit done: %q", got)
	}
}

func TestResumesAPendingAfterCommitPartAndReplacesAnInvalidIndex(t *testing.T) {
	srv, name, db := scratch(t)
	load(t, srv, name, "full/schema-1.0.2.pgsql.sql")
	for _, q := range []string{
		`UPDATE pg_index SET indisvalid = false WHERE indexrelid = 'idx_orders_created'::regclass`,
		`CREATE SCHEMA pgcut`,
		`CREATE TABLE pgcut.after_commit (diff text PRIMARY KEY, statements text NOT NULL,
			recorded_at timestamptz NOT NULL DEFAULT now(), done_at timestamptz)`,
		`INSERT INTO pgcut.after_commit (diff, statements) VALUES ('1.0.1 -> 1.0.2',
			'CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_orders_created ON orders (created_at);')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := upgrade(t, db, basic); err != nil {
		t.Fatal(err)
	}
	if got := query(t, db, `SELECT indisvalid FROM pg_index WHERE indexrelid = 'idx_orders_created'::regclass`); got != "true" {
		t.Errorf("index valid: %s", got)
	}
	if got := query(t, db, `SELECT count(*) FROM pgcut.after_commit WHERE done_at IS NULL`); got != "0" {
		t.Errorf("pending: %s", got)
	}
}

func TestSerializesConcurrentStarts(t *testing.T) {
	srv, name, db := scratch(t)
	load(t, srv, name, "full/schema-1.0.0.pgsql.sql")
	r, err := repo.Load(basic)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make([]Result, 4)
	errs := make([]error, 4)
	for i := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pool := srv.Open(name)
			defer pool.Close()
			results[i], errs[i] = Upgrade(context.Background(), pool, r, func(string, ...any) {})
		}()
	}
	wg.Wait()
	upgraded := 0
	for i := range 4 {
		if errs[i] != nil {
			t.Fatal(errs[i])
		}
		if results[i].Before.Compare(results[i].After) != 0 {
			upgraded++
		}
	}
	if upgraded != 1 || marker(t, db) != "SCHEMA_VERSION__1_0_3" {
		t.Fatalf("upgraded %d times, marker %s", upgraded, marker(t, db))
	}
}

func TestLeavesANewerDatabaseAlone(t *testing.T) {
	_, _, db := scratch(t)
	if _, err := db.Exec(`CREATE TABLE "SCHEMA_VERSION__2_0_0" (id int)`); err != nil {
		t.Fatal(err)
	}
	res, err := upgrade(t, db, basic)
	if err != nil || res.After.String() != "2.0.0" || marker(t, db) != "SCHEMA_VERSION__2_0_0" {
		t.Fatalf("got %+v, %v", res, err)
	}
}

func TestRejectsADatabaseBelowTheOldestSnapshot(t *testing.T) {
	_, _, db := scratch(t)
	if _, err := db.Exec(`CREATE TABLE "SCHEMA_VERSION__0_9_0" (id int)`); err != nil {
		t.Fatal(err)
	}
	if _, err := upgrade(t, db, basic); err == nil || !strings.Contains(err.Error(), "minimum supported 1.0.0") {
		t.Fatalf("got %v", err)
	}
}

func TestRejectsAGapBeforeChangingAnything(t *testing.T) {
	srv, name, db := scratch(t)
	dir := copyDir(t, basic)
	if err := os.Remove(filepath.Join(dir, "diff/schema-diff-1.0.1-1.0.2.pgsql.sql")); err != nil {
		t.Fatal(err)
	}
	load(t, srv, name, "full/schema-1.0.0.pgsql.sql")
	if _, err := upgrade(t, db, dir); err == nil || !strings.Contains(err.Error(), "gap at 1.0.1") {
		t.Fatalf("got %v", err)
	}
	if marker(t, db) != "SCHEMA_VERSION__1_0_0" {
		t.Fatalf("marker %s", marker(t, db))
	}
}

func TestRollsBackAFailingSegment(t *testing.T) {
	srv, name, db := scratch(t)
	dir := copyDir(t, basic)
	bad := "DROP TABLE \"SCHEMA_VERSION__1_0_0\";\nCREATE TABLE \"SCHEMA_VERSION__1_0_1\" (id int);\n" +
		"ALTER TABLE orders ADD COLUMN note text;\nALTER TABLE nope ADD COLUMN x int;\n"
	if err := os.WriteFile(filepath.Join(dir, "diff/schema-diff-1.0.0-1.0.1.pgsql.sql"), []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	load(t, srv, name, "full/schema-1.0.0.pgsql.sql")
	if _, err := upgrade(t, db, dir); err == nil {
		t.Fatal("want an error")
	}
	if marker(t, db) != "SCHEMA_VERSION__1_0_0" || query(t, db, `SELECT attname FROM pg_attribute WHERE attrelid = 'orders'::regclass AND attname = 'note'`) != "" {
		t.Fatalf("not rolled back: marker %s", marker(t, db))
	}
}

func copyDir(t *testing.T, from string) string {
	t.Helper()
	to := t.TempDir()
	if err := os.CopyFS(to, os.DirFS(from)); err != nil {
		t.Fatal(err)
	}
	return to
}
