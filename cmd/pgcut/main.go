// Command pgcut cuts and checks PostgreSQL schema releases. See FORMAT.md.
package main

import (
	"fmt"
	"os"
)

const usage = `pgcut - declarative schema releases for PostgreSQL

Usage: pgcut <command> [args]

Commands (not implemented yet; see FORMAT.md for the design):
  info          show the declared and the last released version
  release       bump the version, write the full snapshot and the diff
  create-diff   regenerate the diff for the current version without bumping
  try-diff      apply the diff to a database and roll back
  apply-diff    apply the diff to a database
  validate      check the release history replays to the declared schema
  collapse      merge old releases and drop their snapshots
  scratch       create a temporary database at the current schema (for codegen)
`

func main() {
	if len(os.Args) < 2 || os.Args[1] == "-h" || os.Args[1] == "--help" || os.Args[1] == "help" {
		fmt.Print(usage)
		return
	}
	fmt.Fprintf(os.Stderr, "pgcut: %s: not implemented yet\n", os.Args[1])
	os.Exit(2)
}
