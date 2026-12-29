# pgcut format, version 1

This is the contract between the `pgcut` CLI, which writes the files, and every
runtime library, which applies them. A runtime is correct when it follows this
document and passes the fixtures in `testdata/split` and `testdata/runtime/cases`.

Key words MUST, MUST NOT and SHOULD are used as in RFC 2119.

## 1. Versions

A version is two or three non-negative integers separated by `.`:
`MAJOR.MINOR[.REVISION]`, matching

```
[0-9]{1,3}([._][0-9]{1,5}){1,2}
```

`_` is accepted as a separator wherever `.` is, because versions are also written
into table names. Versions compare component by component, numerically; a missing
component counts as `0`, so `1.2` equals `1.2.0`. Cutting a release increments the
last component (`0.0.680` → `0.0.681`).

`0.0.0` is the init version: the database holds nothing but the version marker.

## 2. Layout

```
<dir>/
  schema.pgsql.sql                       the declared schema (edited by hand)
  full/schema-<ver>.pgsql.sql            full snapshot of each release
  diff/schema-diff-<from>-<to>.pgsql.sql upgrade from one release to the next
```

`pgsql` is the dialect token. It is the only dialect; it stays in file names for
compatibility.

## 3. The version marker

A database's schema version is the name of one table:

```sql
create table "SCHEMA_VERSION__0_0_681" (id int);
```

The table name is `SCHEMA_VERSION__` followed by the version with `.` replaced by
`_`. `schema.pgsql.sql` MUST create exactly one marker table, and it declares the
version the application requires. Each full snapshot creates its own marker. Each
diff MUST drop the `<from>` marker and create the `<to>` marker, so applying a diff
moves the version as part of the same transaction.

A database MUST NOT contain more than one marker table.

## 4. Diff chain

- A diff's `<from>` MUST be lower than its `<to>`.
- To go from version `A` to version `B`, a runtime takes every diff with
  `from >= A` and `to <= B`, sorts them by `(from, to)`, and checks that they
  form an unbroken chain from `A` to exactly `B`. A gap, or a chain that ends short
  of `B`, is an error; nothing is applied.
- Full snapshots MAY be deleted for old releases (`pgcut collapse`). The lowest
  remaining snapshot is the minimum supported version: a database older than that
  cannot be upgraded and MUST be rejected.

## 5. Applying at startup

A runtime, given the required version `R` (read from `schema.pgsql.sql`):

1. Takes the session advisory lock `423746393673`. The key is fixed so every
   runtime and the CLI exclude each other. A runtime MUST wait for it by polling
   `pg_try_advisory_lock`, never by blocking in `pg_advisory_lock`: a blocked call
   is an open transaction, and the holder's `CREATE INDEX CONCURRENTLY` (section 6)
   waits for every open transaction to end.
2. Reads the current version `C` from the marker table.
3. If the database has no tables at all:
   - if `full/schema-R` exists, applies it, and is done;
   - otherwise applies the newest full snapshot lower than `R` (or the init schema,
     `0.0.0`, if there is none) and continues from its version. It checks the diff chain
     from there to `R` before it applies the snapshot.
4. If `C == R`: done. If `C > R`: the database is from a newer release; the runtime
   SHOULD log an error and MUST NOT change anything.
5. If `C` is below the minimum supported version: error.
6. Otherwise applies the diff chain from `C` to `R` (section 4) in **one
   transaction**, commits, and releases the lock. On any error it rolls back,
   releases the lock and fails.

Because the upgrade is one transaction, a diff MUST NOT contain a statement that
PostgreSQL refuses inside a transaction block — except in the after-commit section.

## 6. The after-commit section

Some statements cannot run inside a transaction: `CREATE INDEX CONCURRENTLY`,
`DROP INDEX CONCURRENTLY`, `REINDEX ... CONCURRENTLY`, `VACUUM`. A diff can carry
them after a marker line:

```sql
CREATE TABLE invoice (...);

-- pgcut:after-commit
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_orders_created ON orders (created_at);
```

- The marker is a line whose entire content is `-- pgcut:after-commit`. A diff has
  at most one. Everything before it is the *main part*; everything after it is the
  *after-commit part*.
- Every after-commit statement MUST be idempotent (`IF NOT EXISTS`, `IF EXISTS`),
  because a runtime may run it more than once.
- **Segments.** When the chain from `C` to `R` contains diffs with an after-commit
  part, the runtime splits it after each such diff. Each segment's main parts run in
  one transaction; then that diff's after-commit statements run; then the next
  segment starts. A later diff can therefore rely on an object an earlier diff
  created after commit.
- **Execution.** After-commit statements run one at a time, with autocommit on,
  split as section 8 describes.
  They MUST NOT be sent as one multi-statement string: PostgreSQL wraps that in an
  implicit transaction.
- **Crash safety.** In the same transaction as a diff's main part, the runtime
  records the diff's after-commit statements as pending in the table
  `pgcut.after_commit` (it creates the `pgcut` schema and the table when it first
  needs them):

  ```sql
  CREATE TABLE pgcut.after_commit (
      diff        text PRIMARY KEY,         -- '<from> -> <to>'
      statements  text NOT NULL,            -- the after-commit part, as written
      recorded_at timestamptz NOT NULL DEFAULT now(),
      done_at     timestamptz               -- null while pending
  );
  ```

  It sets `done_at` once every statement has succeeded. At startup, under the lock,
  pending entries run before anything else, from the stored text: the diff file may
  be gone by then.
- **Invalid indexes.** A failed concurrent index build leaves an `INVALID` index,
  which `IF NOT EXISTS` would then skip. Before running a `CREATE INDEX
  CONCURRENTLY`, the runtime MUST drop an existing index of that name whose
  `pg_index.indisvalid` is false.
- **Merging.** A tool that merges several diffs into one keeps two groups: all main parts first, then one
  marker, then all after-commit parts, each group in chain order.

## 7. What the CLI guarantees

A full snapshot is a byte-for-byte copy of `schema.pgsql.sql` at the time of the
release.

`pgcut create-diff` generates the diff with a diff engine. No engine knows every
PostgreSQL object, so the diff is a proposal that a person reviews. A statement the
engine flags as losing data or being incorrect (for example, a column rename comes
out as a drop plus an add) is preceded by a line

```sql
-- pgcut:hazard DELETES_DATA: Deletes all values in the column
```

The reviewer fixes the SQL if needed and deletes the line.

`pgcut validate` fails when:

- the layout is wrong: a missing or wrong marker, a gap, a duplicate or a reversed
  range in the diff chain, a missing snapshot, or `schema.pgsql.sql` differing from
  the snapshot of its own version;
- a diff still has a `-- pgcut:hazard` line;
- a main part contains a statement PostgreSQL refuses inside a transaction;
- a diff has more than one after-commit marker;
- replaying a diff does not reproduce its to-snapshot. The replay loads the
  from-snapshot into a scratch database, applies the main part in one transaction
  and the after-commit part statement by statement, and compares `pg_dump --schema-only`
  of the result with that of the to-snapshot. Column order and comments are ignored.
  This check catches whatever the diff engine missed.

## 8. Splitting statements

Where a runtime must run statements one at a time (the after-commit part), it splits
the text at `;` outside of:

- single-quoted strings (`''` inside is a quote; in `E'...'` a backslash escapes the
  next character), and double-quoted identifiers (`""` inside is a quote);
- dollar-quoted strings, `$$...$$` or `$tag$...$tag$` (`$1` is a parameter, not a tag);
- `--` line comments and `/* */` block comments, which nest;
- the body of `BEGIN ATOMIC ... END`, where `CASE ... END` nests.

Each statement is trimmed and loses its `;`. Text that holds only comments and
whitespace is not a statement. `testdata/split` holds cases every runtime MUST pass.
