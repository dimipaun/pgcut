# pgcut

Declarative schema releases for PostgreSQL.

You keep one file, `schema.pgsql.sql`, that says what the database should look like.
When you are ready, you *cut* a release: pgcut bumps the version, snapshots the full
schema, and generates the diff from the previous release. Both are committed and
reviewed like code. At startup, your application brings any database — empty or
several releases behind — to the version it was built for, in one transaction.

> **Status: early.** The on-disk format is specified in [FORMAT.md](FORMAT.md) and is
> extracted from a tool already used in production, with hundreds of releases behind it.
> The Go CLI and the Java runtime are being written now.

## Why

- **The schema file is the source of truth.** No hand-written migration chain to
  read through to know what a table looks like.
- **Diffs are generated, then reviewed.** You read and, when needed, edit the SQL
  that will run — it is never hidden behind an ORM.
- **Upgrades are atomic.** Every pending diff applies in one transaction, under an
  advisory lock, so concurrent instances cannot race and a failure leaves nothing
  half-done.
- **Statements that cannot run in a transaction still work.** `CREATE INDEX
  CONCURRENTLY` and friends go in an after-commit section of the diff (see FORMAT.md).
- **PostgreSQL only, on purpose.** No lowest-common-denominator SQL.

## Pieces

| Piece | Language | What it does |
| --- | --- | --- |
| `pgcut` CLI | Go | cut releases, generate and try diffs, validate the history, collapse old releases |
| `pgcut-runtime` | Java (`io.github.dimipaun`) | applies pending releases when your application starts |
| `pgcut-jooq` | Java | helper for generating jOOQ code against a scratch database at the current schema |

Runtimes for other languages only need to implement [FORMAT.md](FORMAT.md) and pass
the shared conformance fixtures.

## License

MIT — see [LICENSE](LICENSE).
