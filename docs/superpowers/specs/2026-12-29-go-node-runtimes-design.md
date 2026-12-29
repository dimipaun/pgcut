# Go and Node runtimes

## Intent

Go and Node applications can bring their database to the declared version at startup, in-process,
on their own connection, as Java applications do with `pgcut-runtime`.

**Goals:** a public Go package, an npm package, and one set of upgrade scenarios that every runtime passes.

**Non-goals:** Python or other languages, `postgres.js`, authoring commands (`release`, `validate`...)
outside the CLI, and any change to the on-disk format.

**Failure would be:** runtimes that behave differently on the same schema directory.

## Approaches

| Piece | Picked | Considered | Why |
| --- | --- | --- | --- |
| Go | public package in the existing module | separate module | one tag per release; CLI dependencies are in the module graph but not compiled in |
| Node | native TypeScript on `pg` | Go compiled to WebAssembly | small and debuggable; shared fixtures contain the cost of a third implementation |

## Go: `github.com/dimipaun/pgcut`

```go
func Apply(ctx context.Context, db *sql.DB, schema fs.FS) (Result, error)

type Result struct {
	Before string // "" for a database that was empty
	After  string
}
```

- A thin package at the module root over `internal/apply`, which the CLI keeps using. Progress goes to `log/slog`.
- `internal/repo` reads through `fs.FS`, so `embed.FS` and `os.DirFS` both work. The CLI passes `os.DirFS(dir)`;
  `release` and `collapse` still write and delete on disk.
- Minimum Go stays 1.25.5: the pg-schema-diff fork requires it.

## Node: `pgcut` on npm, in `node/`

```ts
export async function apply(client: Client, dir: string | URL): Promise<Result>;

export interface Result {
  before: string | null; // null for a database that was empty
  after: string;
}
```

- ESM with type declarations, Node 22 or newer, no runtime dependencies. `Client` is a structural type that
  a connected `pg` `Client` or `PoolClient` satisfies; `pg` itself is only a dev dependency.
- `apply` throws on a `Pool`: the lock and the upgrade must share one connection.
- The caller must not have a transaction open. This is documented, not detected.
- `URL` is accepted so an app can use `new URL("../db", import.meta.url)`, independent of the working directory.
- An optional third argument, `{ log }`, receives progress messages. The default is silent.
- It ports the Go and Java logic: version, repo, splitter, apply. FORMAT.md is the authority where they differ.

## Shared scenarios

`testdata/runtime/cases/<name>/`:

| File | Meaning |
| --- | --- |
| `before.sql` | optional: state of the database before the upgrade |
| `schema/` | optional: the schema directory; `testdata/runtime/basic` when absent |
| `expected.properties` | `before`, `after`, `marker`, and `error` (a substring of the message) when it must fail |
| `check.sql` | optional: a query that must return one row holding true |

`marker` is checked after failures too, which proves the rollback. The format is `key=value` lines, so no
language needs a parser dependency.

Cases, moved from the existing Go and Java tests: empty database, upgrade in segments, resume a pending
after-commit part with an invalid index, newer database, database below the oldest snapshot, gap in the
chain, failing segment. Concurrent starts and API-specific behaviour stay as tests in each language.
`testdata/split` is already shared; Node runs it too.

## Release

- Go needs nothing new: the tag releases it.
- npm: a job in `release.yml`, behind the same `release` environment and tag guard, publishes `node/` at the
  tag's version. It should use npm trusted publishing, so no token is stored.
- Owner, once: claim the npm name with a first manual publish and set up the trusted publisher. Confirm the
  exact steps against npm's documentation while implementing; RELEASING.md records them.
- Changed while implementing: npm now has staged publishing, so the job stages the version and the owner approves
  it with 2FA, as with Maven Central. It therefore does not wait for the Java job.

## Delivery

1. **PR 1:** shared scenarios (Go and Java run them), `fs.FS` in `internal/repo`, the public Go package, README.
2. **PR 2:** the Node package, its CI job on Node 22 and 24, the npm release job, README and RELEASING.md.

The README also gains a line that `pgcut upgrade` covers other languages from a deploy step, and FORMAT.md
drops "(to come)" from its fixtures reference.

## Left to the builder

Internal file layout, test helpers and exact log wording. Error messages must contain the substrings the
shared scenarios expect.
