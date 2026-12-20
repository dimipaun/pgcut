// Package pg runs the PostgreSQL work pgcut needs: scratch databases, loading SQL with psql,
// and schema dumps with pg_dump. psql and pg_dump must be on PATH.
package pg

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v4"
	"github.com/jackc/pgx/v4/stdlib"
)

// Server is a PostgreSQL server pgcut may create and drop scratch databases on.
type Server struct {
	cfg *pgx.ConnConfig
}

// Connect parses a connection string (URL or key=value; empty means the PG* environment).
// Without a database name it uses "postgres" for its own maintenance connection.
func Connect(dsn string) (*Server, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	if cfg.Database == "" {
		cfg.Database = "postgres"
	}
	return &Server{cfg}, nil
}

// Open returns a pool on the named database.
func (s *Server) Open(db string) *sql.DB {
	cfg := s.cfg.Copy()
	cfg.Database = db
	pool := stdlib.OpenDB(*cfg)
	pool.SetMaxOpenConns(5)
	return pool
}

// Scratch creates an empty database and returns its name and a function that drops it.
func (s *Server) Scratch(ctx context.Context) (string, func(), error) {
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		return "", nil, err
	}
	name := "pgcut_scratch_" + hex.EncodeToString(buf)
	admin := s.Open(s.cfg.Database)
	defer admin.Close()
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE "+name); err != nil {
		return "", nil, fmt.Errorf("creating scratch database: %w", err)
	}
	drop := func() {
		a := s.Open(s.cfg.Database)
		defer a.Close()
		_, _ = a.ExecContext(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	}
	return name, drop, nil
}

// Env carries the connection settings to psql, pg_dump or any child process without putting the password
// on a command line.
func (s *Server) Env(db string) []string {
	env := append(os.Environ(),
		"PGHOST="+s.cfg.Host,
		"PGPORT="+strconv.Itoa(int(s.cfg.Port)),
		"PGUSER="+s.cfg.User,
		"PGDATABASE="+db,
	)
	if s.cfg.Password != "" {
		env = append(env, "PGPASSWORD="+s.cfg.Password)
	}
	return env
}

func (s *Server) run(ctx context.Context, db, name string, stdin string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = s.Env(db)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(errOut.String()))
	}
	return out.String(), nil
}

// JDBCURL is a JDBC URL for the named database, without credentials (they are in Env).
// A Unix socket (pgx's host is then the socket directory, its default when PGHOST is unset)
// becomes localhost: pgjdbc cannot open a Unix socket without an extra library, so Java
// clients reach the same server over TCP, which must therefore listen on localhost.
func (s *Server) JDBCURL(db string) string {
	return jdbcURL(s.cfg.Host, s.cfg.Port, db)
}

func jdbcURL(host string, port uint16, db string) string {
	switch {
	case strings.HasPrefix(host, "/"):
		host = "localhost"
	case strings.Contains(host, ":"):
		host = "[" + host + "]" // IPv6 literal
	}
	return fmt.Sprintf("jdbc:postgresql://%s:%d/%s", host, port, db)
}

// Exec runs SQL with psql, stopping at the first error. With oneTx the whole script is one
// transaction, the way a runtime applies a diff's main part.
func (s *Server) Exec(ctx context.Context, db, sqlText string, oneTx bool) error {
	args := []string{"-X", "-q", "-v", "ON_ERROR_STOP=1"}
	if oneTx {
		args = append(args, "-1")
	}
	_, err := s.run(ctx, db, "psql", sqlText, args...)
	return err
}

// Dump returns the schema of a database as pg_dump prints it.
func (s *Server) Dump(ctx context.Context, db string) (string, error) {
	return s.run(ctx, db, "pg_dump", "", "--schema-only", "--no-owner", "--no-privileges")
}
