package pgcut_test

import (
	"context"
	"embed"
	"io/fs"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/dimipaun/pgcut"
	"github.com/dimipaun/pgcut/internal/pg"
)

//go:embed testdata/runtime/basic
var files embed.FS

func TestApplyFromEmbeddedFiles(t *testing.T) {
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
	defer drop()
	db := srv.Open(name)
	defer db.Close()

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
