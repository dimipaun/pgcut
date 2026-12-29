// Package pgcut brings a PostgreSQL database to the schema version its application requires, as FORMAT.md
// describes. Typical use, at application startup:
//
//	//go:embed db
//	var files embed.FS
//
//	schema, err := fs.Sub(files, "db")
//	...
//	res, err := pgcut.Apply(ctx, db, schema)
package pgcut

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"log/slog"

	"github.com/dimipaun/pgcut/internal/apply"
	"github.com/dimipaun/pgcut/internal/repo"
)

// Result says what Apply did. Before is empty for a database that was empty.
type Result struct {
	Before, After string
}

// Apply brings the database to the version that schema.pgsql.sql, at the root of schema, declares. It holds
// one connection of db and the pgcut advisory lock throughout, so concurrent application starts are safe.
// A failing segment of the upgrade is rolled back. A database newer than the declared version is left alone.
func Apply(ctx context.Context, db *sql.DB, schema fs.FS) (Result, error) {
	r, err := repo.LoadFS(schema)
	if err != nil {
		return Result{}, fmt.Errorf("pgcut: %w", err)
	}
	res, err := apply.Upgrade(ctx, db, r, func(format string, args ...any) {
		slog.InfoContext(ctx, "pgcut: "+fmt.Sprintf(format, args...))
	})
	if err != nil {
		return Result{}, fmt.Errorf("pgcut: %w", err)
	}
	if res.After.Compare(r.Declared) > 0 {
		slog.ErrorContext(ctx, "pgcut: the database schema is newer than this application requires",
			"database", res.After.String(), "required", r.Declared.String())
	}
	out := Result{After: res.After.String()}
	if res.Before != nil {
		out.Before = res.Before.String()
	}
	return out, nil
}
