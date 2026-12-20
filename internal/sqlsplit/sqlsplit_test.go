package sqlsplit

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const next = "-- pgcut:next"

// TestFixtures runs the cases shared with the other runtimes.
func TestFixtures(t *testing.T) {
	inputs, err := filepath.Glob("../../testdata/split/*.sql")
	if err != nil || len(inputs) == 0 {
		t.Fatalf("no fixtures: %v", err)
	}
	for _, in := range inputs {
		name := strings.TrimSuffix(filepath.Base(in), ".sql")
		t.Run(name, func(t *testing.T) {
			sql, err := os.ReadFile(in)
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(strings.TrimSuffix(in, ".sql") + ".out")
			if err != nil {
				t.Fatal(err)
			}
			if got := Split(string(sql)); !slices.Equal(got, expected(string(want))) {
				t.Errorf("got %q\nwant %q", got, expected(string(want)))
			}
		})
	}
}

func expected(out string) []string {
	var stmts []string
	for _, s := range strings.Split(out, "\n"+next+"\n") {
		if s = strings.TrimSpace(s); s != "" {
			stmts = append(stmts, s)
		}
	}
	return stmts
}
