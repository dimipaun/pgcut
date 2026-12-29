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
	"github.com/dimipaun/pgcut/internal/version"
)

const (
	basic = "../../testdata/runtime/basic"
	cases = "../../testdata/runtime/cases"
)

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

// load runs a SQL file through the driver; it reports false if there is no such file.
func load(t *testing.T, db *sql.DB, file string) bool {
	t.Helper()
	body, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return false
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(string(body)); err != nil {
		t.Fatal(err)
	}
	return true
}

func properties(t *testing.T, file string) map[string]string {
	t.Helper()
	body, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(string(body)), "\n") {
		k, v, _ := strings.Cut(l, "=")
		out[k] = strings.TrimSpace(v)
	}
	return out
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

// TestCases runs the scenarios shared with the other runtimes (testdata/runtime/README.md).
func TestCases(t *testing.T) {
	dirs, err := filepath.Glob(cases + "/*")
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no cases: %v", err)
	}
	for _, dir := range dirs {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			_, _, db := scratch(t)
			want := properties(t, filepath.Join(dir, "expected.properties"))
			load(t, db, filepath.Join(dir, "before.sql"))
			schema := filepath.Join(dir, "schema")
			if _, err := os.Stat(schema); os.IsNotExist(err) {
				schema = basic
			}
			r, err := repo.Load(schema)
			if err != nil {
				t.Fatal(err)
			}
			res, err := Upgrade(context.Background(), db, r, t.Logf)
			if want["error"] != "" {
				if err == nil || !strings.Contains(err.Error(), want["error"]) {
					t.Errorf("want an error containing %q, got %v", want["error"], err)
				}
			} else if err != nil {
				t.Fatal(err)
			} else {
				before := ""
				if res.Before != nil {
					before = res.Before.String()
				}
				if before != want["before"] || res.After.String() != want["after"] {
					t.Errorf("got %q -> %q, want %q -> %q", before, res.After, want["before"], want["after"])
				}
			}
			wantMarker := ""
			if v := want["marker"]; v != "" {
				wantMarker = version.MustParse(v).MarkerTable()
			}
			if got := marker(t, db); got != wantMarker {
				t.Errorf("marker %q, want %q", got, wantMarker)
			}
			check, err := os.ReadFile(filepath.Join(dir, "check.sql"))
			if os.IsNotExist(err) {
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := query(t, db, string(check)); got != "true" {
				t.Errorf("check.sql returned %q", got)
			}
		})
	}
}

func TestSerializesConcurrentStarts(t *testing.T) {
	srv, name, db := scratch(t)
	if !load(t, db, basic+"/full/schema-1.0.0.pgsql.sql") {
		t.Fatal("no 1.0.0 snapshot")
	}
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
