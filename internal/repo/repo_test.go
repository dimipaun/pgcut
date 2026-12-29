package repo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

const s1 = `create table "SCHEMA_VERSION__0_0_1" (id int);`
const s2 = `create table "SCHEMA_VERSION__0_0_2" (id int); create table t (id int);`

func fixture(t *testing.T) string {
	dir := t.TempDir()
	write(t, dir, SchemaFile, s2)
	write(t, dir, "full/schema-0.0.1.pgsql.sql", s1)
	write(t, dir, "full/schema-0.0.2.pgsql.sql", s2)
	write(t, dir, "diff/schema-diff-0.0.1-0.0.2.pgsql.sql",
		`DROP TABLE "SCHEMA_VERSION__0_0_1"; CREATE TABLE "public"."SCHEMA_VERSION__0_0_2" (id int); create table t (id int);`)
	return dir
}

func check(t *testing.T, dir string) string {
	t.Helper()
	r, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	var msgs []string
	for _, e := range r.Check() {
		msgs = append(msgs, e.Error())
	}
	return strings.Join(msgs, "\n")
}

func TestCheckAcceptsAGoodRepo(t *testing.T) {
	if got := check(t, fixture(t)); got != "" {
		t.Errorf("unexpected problems:\n%s", got)
	}
}

func TestCheckFindsProblems(t *testing.T) {
	cases := map[string]struct {
		mutate func(dir string)
		want   string
	}{
		"schema drifted from its snapshot": {
			func(d string) { write(t, d, SchemaFile, s2+" create table u (id int);") },
			"differs from schema-0.0.2",
		},
		"diff misses the drop marker": {
			func(d string) {
				write(t, d, "diff/schema-diff-0.0.1-0.0.2.pgsql.sql", `CREATE TABLE "SCHEMA_VERSION__0_0_2" (id int);`)
			},
			"must drop the marker for 0.0.1",
		},
		"gap in the chain": {
			func(d string) {
				os.Remove(filepath.Join(d, "diff/schema-diff-0.0.1-0.0.2.pgsql.sql"))
			},
			"no diff starts at 0.0.1",
		},
		"two after-commit markers": {
			func(d string) {
				write(t, d, "diff/schema-diff-0.0.1-0.0.2.pgsql.sql",
					"DROP TABLE \"SCHEMA_VERSION__0_0_1\"; CREATE TABLE \"SCHEMA_VERSION__0_0_2\" (id int);\n"+
						AfterCommitMarker+"\n"+AfterCommitMarker+"\n")
			},
			"more than one",
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir := fixture(t)
			c.mutate(dir)
			if got := check(t, dir); !strings.Contains(got, c.want) {
				t.Errorf("want a problem containing %q, got:\n%s", c.want, got)
			}
		})
	}
}

func TestLoadNamesTheDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "wrong")
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), dir) {
		t.Errorf("got %v", err)
	}
}

func TestLoadTakesAnEmptyDirAsTheCurrentOne(t *testing.T) {
	t.Chdir(fixture(t))
	if _, err := Load(""); err != nil {
		t.Error(err)
	}
}

func TestSplitAfterCommit(t *testing.T) {
	s, err := SplitAfterCommit("a;\n" + AfterCommitMarker + "\nb;\n")
	if err != nil || s.Main != "a;\n" || s.AfterCommit != "b;\n" {
		t.Errorf("got %+v, %v", s, err)
	}
	// The marker must be the whole line; a mention inside other text is not a split.
	s, _ = SplitAfterCommit("-- see " + AfterCommitMarker + "\na;\n")
	if s.AfterCommit != "" {
		t.Errorf("split on a partial line: %+v", s)
	}
}
