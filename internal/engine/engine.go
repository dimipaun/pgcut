// Package engine generates the SQL that moves one schema to another. It is the only code that
// knows which diff engine pgcut uses (today pg-schema-diff); swapping engines replaces this package.
//
// No engine is trusted to be complete: `pgcut validate` replays every diff and compares the result
// with the declared schema, so an object the engine misses fails the release instead of shipping.
package engine

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/dimipaun/pg-schema-diff/pkg/diff"
)

type Hazard struct {
	Type, Message string
}

type Statement struct {
	SQL     string
	Hazards []Hazard
}

// Diff returns the statements that turn the schema of from into the schema of to.
// They run in one transaction, so no CONCURRENTLY; pgcut adds those in the after-commit section.
func Diff(ctx context.Context, from, to *sql.DB) ([]Statement, error) {
	plan, err := diff.Generate(ctx,
		diff.DBSchemaSource(from),
		diff.DBSchemaSource(to),
		diff.WithNoConcurrentIndexOps(),
		diff.WithDoNotValidatePlan(), // pgcut validates by replay instead
	)
	if err != nil {
		return nil, fmt.Errorf("diff engine: %w", err)
	}
	out := make([]Statement, len(plan.Statements))
	for i, s := range plan.Statements {
		out[i].SQL = s.DDL
		for _, h := range s.Hazards {
			out[i].Hazards = append(out[i].Hazards, Hazard{h.Type, h.Message})
		}
	}
	return out, nil
}
