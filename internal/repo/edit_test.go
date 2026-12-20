package repo

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dimipaun/pgcut/internal/version"
)

func copyBasic(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../testdata/runtime/basic")); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestInitWritesTheInitMarkerOnce(t *testing.T) {
	dir := t.TempDir()
	if err := Init(dir); err != nil {
		t.Fatal(err)
	}
	r, err := Load(dir)
	if err != nil || r.Declared.String() != "0.0.0" || len(r.Check()) != 0 {
		t.Fatalf("got %v %v %v", r, err, r.Check())
	}
	if err := Init(dir); err == nil {
		t.Fatal("a second init must fail")
	}
}

func TestBumpMovesTheMarkerOnlyOnceAndKeepsTheRest(t *testing.T) {
	dir := copyBasic(t)
	r, _ := Load(dir)
	next, err := r.Bump()
	if err != nil || next.String() != "1.0.4" {
		t.Fatalf("got %v %v", next, err)
	}
	body, _ := os.ReadFile(filepath.Join(dir, SchemaFile))
	if !strings.HasPrefix(string(body), `create table "SCHEMA_VERSION__1_0_4" (id int);`) || !strings.Contains(string(body), "CLUSTER ON") {
		t.Fatalf("schema now:\n%s", body)
	}
	if _, err := r.Bump(); !errors.Is(err, ErrNotReleased) {
		t.Fatalf("a second bump must refuse, got %v", err)
	}
}

func TestCollapseDeletesHistoryBelowTheBaseline(t *testing.T) {
	dir := copyBasic(t)
	r, _ := Load(dir)
	gone, err := r.Collapse(version.MustParse("1.0.2"), true)
	if err != nil || len(gone) != 4 { // full 1.0.0, 1.0.1; diffs from 1.0.0, 1.0.1
		t.Fatalf("dry run: %v %v", gone, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "full/schema-1.0.0.pgsql.sql")); err != nil {
		t.Fatal("a dry run must not delete")
	}
	if _, err := r.Collapse(version.MustParse("1.0.2"), false); err != nil {
		t.Fatal(err)
	}
	if len(r.Fulls) != 2 || len(r.Diffs) != 1 || r.Fulls[0].Version.String() != "1.0.2" {
		t.Fatalf("after: %d fulls, %d diffs", len(r.Fulls), len(r.Diffs))
	}
	if _, err := r.Collapse(version.MustParse("0.9.0"), true); err == nil {
		t.Fatal("a baseline without a snapshot must fail")
	}
}
