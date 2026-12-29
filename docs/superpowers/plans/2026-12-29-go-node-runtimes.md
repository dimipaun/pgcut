# Go and Node Runtimes Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Go and Node applications apply pgcut releases in-process, and every runtime passes the same upgrade scenarios.

**Architecture:** The Go package is a thin public layer over `internal/apply`, with `internal/repo` reading through `fs.FS`. Node is a TypeScript port taking a connected `pg` client. Go, Java and Node run the scenarios in `testdata/runtime/cases`.

**Tech Stack:** Go 1.25.5+, Java 17 (JUnit 5), TypeScript on Node 22+ (`node:test`), PostgreSQL 17.

**Spec:** `docs/superpowers/specs/2026-12-29-go-node-runtimes-design.md`

## Global Constraints

- No on-disk format change. FORMAT.md is the authority where implementations differ.
- The root Go package adds no module dependency. The npm package has no runtime dependency; `pg` is dev-only.
- Go minimum stays 1.25.5. Node minimum is 22, ESM only.
- Advisory lock key `423746393673`, always polled with `pg_try_advisory_lock`.
- Database tests skip when their variable is unset: `PGCUT_TEST_DSN` (Go, Node), `PGCUT_TEST_JDBC_URL` (Java).
- PR 1 is tasks 1-2, PR 2 is tasks 3-4. Tags, secrets and the first npm publish are the owner's.

## Review Focus

1. A schema checked out with CRLF line endings: the after-commit marker is still recognised (tasks 1, 3).
2. The connection dies mid-upgrade: the caller sees the original error, not the failed rollback or unlock (task 3).
3. A Go app embeds `db` but forgets `fs.Sub`: the error names `schema.pgsql.sql` (task 2).
4. A two-part version such as `1.2` equals `1.2.0` in Node as elsewhere (task 3).
5. A Node app started from another working directory: a `file:` URL still finds the schema (task 3).

---

## PR 1: shared scenarios and Go

### Task 1: Shared upgrade scenarios

**Files:**
- Create: `testdata/runtime/README.md`, `testdata/runtime/cases/<name>/{before.sql,expected.properties,check.sql,schema/}`
- Modify: `internal/apply/apply_test.go`, `java/pgcut-runtime/src/test/java/io/github/dimipaun/pgcut/PgCutTest.java`, `FORMAT.md`

**Interfaces:**
- Produces: the case format in the spec. An absent `before` means an empty database. When `error` is present, `before` and `after` are not checked; `marker` always is.

| Case | before.sql | schema | expected | check.sql |
| --- | --- | --- | --- | --- |
| `empty` | none | basic | after 1.0.3, marker 1.0.3 | `pgcut.after_commit` does not exist |
| `segments` | 1.0.0 snapshot | basic | before 1.0.0, after 1.0.3, marker 1.0.3 | index valid and clustered, and `1.0.1 -> 1.0.2` done |
| `resume` | 1.0.2 snapshot, index marked invalid, pending row | basic | before 1.0.2, after 1.0.3, marker 1.0.3 | index valid, nothing pending |
| `newer` | marker 2.0.0 | basic | before and after 2.0.0, marker 2.0.0 | none |
| `too-old` | marker 0.9.0 | basic | error `minimum supported 1.0.0`, marker 0.9.0 | none |
| `gap` | 1.0.0 snapshot | own, without the 1.0.1-1.0.2 diff | error `gap at 1.0.1`, marker 1.0.0 | none |
| `rollback` | 1.0.0 snapshot | own, first diff adds `orders.note` then alters missing table `nope` | error `nope`, marker 1.0.0 | `orders.note` does not exist |
| `crlf` | 1.0.0 snapshot | own, 1.0.0 to 1.0.1 with CRLF and an after-commit index | before 1.0.0, after 1.0.1, marker 1.0.1 | index exists, and `1.0.0 -> 1.0.1` done |

- [ ] **Step 1:** Write the cases and the README describing the format. Protect `crlf` with a `.gitattributes` line: `testdata/runtime/cases/crlf/schema/** -text`.
- [ ] **Step 2:** Go: replace the tests the cases cover with `TestCases`, one subtest per directory, failing if none are found. Load SQL through `*sql.DB`, not `psql`. Keep `TestSerializesConcurrentStarts`.
- [ ] **Step 3:** Java: do the same with a `@ParameterizedTest` named `cases`. Keep concurrent starts, the classpath test, and auto-commit being restored after success and failure.
- [ ] **Step 4:** Change "(to come)" in FORMAT.md to name `testdata/split` and `testdata/runtime/cases`.
- [ ] **Step 5:** Run `go test ./...` and `./gradlew build` with a database. Expected: all eight cases pass in both, none skipped.
- [ ] **Step 6:** Mutation check: make Go commit after each diff; `rollback` must fail. Revert. (Committing on error proves nothing: PostgreSQL rolls a failed transaction back.)
- [ ] **Step 7:** Commit.

### Task 2: Public Go package

**Files:**
- Create: `pgcut.go`, `pgcut_test.go`
- Modify: `internal/repo/repo.go`, `internal/apply/apply.go`, `README.md`

**Interfaces:**
- Produces: `repo.LoadFS(fsys fs.FS) (*Repo, error)`; `func (f Full) Read() ([]byte, error)`; `func (d Diff) Read() ([]byte, error)`; `pgcut.Apply(ctx context.Context, db *sql.DB, schema fs.FS) (Result, error)`; `pgcut.Result{Before, After string}`.

`Load(dir)` stays and keeps `Path` as the path on disk, so the CLI, `Check`, `Bump` and `Collapse` do not change. `apply` reads only through `Read()`.

- [ ] **Step 1:** Write failing tests in package `pgcut_test`:
  - `TestApplyFromEmbeddedFiles`: `//go:embed testdata/runtime/basic` plus `fs.Sub`; the first call returns `{"", "1.0.3"}`, the second `{"1.0.3", "1.0.3"}`.
  - `TestApplyNamesTheMissingSchemaFile`: an empty `fstest.MapFS` and a nil `*sql.DB`; the error contains `schema.pgsql.sql`. Needs no database.
- [ ] **Step 2:** Run `go test .`. Expected: does not compile, `Apply` undefined.
- [ ] **Step 3:** Implement. Load the schema before touching `db`. Log through `slog.InfoContext`.
- [ ] **Step 4:** Run `go vet ./... && go test ./...` with a database. Expected: pass.
- [ ] **Step 5:** README: "Applying releases from Go" with the embed example, the Pieces table, and a line that `pgcut upgrade` serves other languages from a deploy step without needing `psql`.
- [ ] **Step 6:** Commit, push, open PR 1.

---

## PR 2: Node

### Task 3: npm package `pgcut`

**Files:**
- Create: `node/package.json`, `node/package-lock.json`, `node/tsconfig.json`, `node/.gitignore`, `node/README.md`, `node/src/{index,repo,splitter,version}.ts`, `node/test/{apply,splitter,version}.test.ts`
- Modify: `.github/workflows/ci.yml`, `README.md`

**Interfaces:**
- Produces:

```ts
export interface Client {
  query(text: string, values?: unknown[]): Promise<{ rows: any[] }>;
}
export interface Result { before: string | null; after: string }
export interface Options { log?: (message: string) => void }
export function apply(client: Client, dir: string | URL, options?: Options): Promise<Result>;
```

- [ ] **Step 1:** Write failing tests:
  - `splitter`: every `testdata/split` pair.
  - `version`: `1.2` equals `1.2.0`; `0.0.9` is below `0.0.10`; `1` and `1.2.3.4` are rejected.
  - `apply`: every shared case; four concurrent clients, of which exactly one upgrades; a `file:` URL works; a `Pool` is rejected with a message containing `Pool`; a fake client whose upgrade query fails, and whose `ROLLBACK` and unlock then fail too, surfaces the first error.
- [ ] **Step 2:** Run `npm test`. Expected: fail, modules missing.
- [ ] **Step 3:** Port `internal/version`, `internal/repo` (loading and `SplitAfterCommit` only), `internal/sqlsplit` and `internal/apply`. Detect a pool by its numeric `totalCount`. Send multi-statement SQL without a values array, so `pg` uses the simple protocol.
- [ ] **Step 4:** Run `npm test && npm run build && npm pack --dry-run`. Expected: tests pass; the tarball holds only `dist`, README, LICENSE and package.json.
- [ ] **Step 5:** Add a `node` CI job on Node 22 and 24 with the PostgreSQL 17 service, and the README section. State that the client must have no open transaction.
- [ ] **Step 6:** Commit.

### Task 4: npm release

**Files:**
- Modify: `.github/workflows/release.yml`, `RELEASING.md`

- [ ] **Step 1:** Read npm's trusted publishing documentation: required npm version, workflow permissions, and whether the package must exist first.
- [ ] **Step 2:** Add an `npm` job with `needs: publish`, `environment: release` and `id-token: write`. It sets the version from the tag, builds, tests and publishes `node/`. Pin actions by commit, use no cache, and store no token.
- [ ] **Step 3:** RELEASING.md: the owner's one-time npm steps, and that npm publishes at once with no staging.
- [ ] **Step 4:** Check the workflow with `actionlint` and `npm publish --dry-run`. Expected: no errors.
- [ ] **Step 5:** Commit, push, open PR 2.
