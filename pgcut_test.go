package pgcut_test

import (
	"bytes"
	"context"
	"database/sql"
	"embed"
	"io/fs"
	"log/slog"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/dimipaun/pgcut"
	"github.com/dimipaun/pgcut/internal/pg"
)

//go:embed testdata/runtime/basic
var files embed.FS

func scratch(t *testing.T) *sql.DB {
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
	return db
}

func TestApplyFromEmbeddedFiles(t *testing.T) {
	db := scratch(t)
	schema, err := fs.Sub(files, "testdata/runtime/basic")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []pgcut.Result{{Before: "", After: "1.0.3"}, {Before: "1.0.3", After: "1.0.3"}} {
		got, err := pgcut.Apply(context.Background(), db, schema)
		if err != nil || got != want {
			t.Fatalf("got %+v, %v; want %+v", got, err, want)
		}
	}
}

// A forgotten fs.Sub leaves the schema directory one level down.
func TestApplyNamesTheMissingSchemaFile(t *testing.T) {
	_, err := pgcut.Apply(context.Background(), nil, fstest.MapFS{})
	if err == nil || !strings.Contains(err.Error(), "schema.pgsql.sql") {
		t.Fatalf("got %v", err)
	}
}

func TestApplyLogsAnErrorForANewerDatabase(t *testing.T) {
	db := scratch(t)
	if _, err := db.Exec(`CREATE TABLE "SCHEMA_VERSION__2_0_0" (id int)`); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil)))
	defer slog.SetDefault(old)
	res, err := pgcut.Apply(context.Background(), db, os.DirFS("testdata/runtime/basic"))
	if err != nil || res.After != "2.0.0" || !strings.Contains(out.String(), "level=ERROR") {
		t.Fatalf("got %+v, %v, log:\n%s", res, err, out.String())
	}
}
