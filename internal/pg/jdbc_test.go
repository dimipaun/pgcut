package pg

import (
	"testing"

	"github.com/jackc/pgx/v4"
)

func TestJDBCURL(t *testing.T) {
	for _, tc := range []struct{ dsn, want string }{
		{"host=/private/tmp port=5432", "jdbc:postgresql://localhost:5432/scratch"},
		{"host=/var/run/postgresql port=5433", "jdbc:postgresql://localhost:5433/scratch"},
		{"host=db.example.com port=6432", "jdbc:postgresql://db.example.com:6432/scratch"},
		{"host=127.0.0.1", "jdbc:postgresql://127.0.0.1:5432/scratch"},
		{"host=::1 port=5432", "jdbc:postgresql://[::1]:5432/scratch"},
	} {
		cfg, err := pgx.ParseConfig(tc.dsn)
		if err != nil {
			t.Fatal(err)
		}
		if got := (&Server{cfg}).JDBCURL("scratch"); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.dsn, got, tc.want)
		}
	}
}
