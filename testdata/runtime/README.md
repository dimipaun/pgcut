# Upgrade scenarios

`basic` is a schema directory with a short history. Every runtime runs each directory in `cases` against a
new, empty database:

| File | Meaning |
| --- | --- |
| `before.sql` | the database before the upgrade; without it the database is empty |
| `schema/` | the schema directory to apply; without it, `basic` |
| `expected.properties` | `key=value` lines, see below |
| `check.sql` | a query that must return one row holding true after the upgrade |

- `before`, `after`: the versions the runtime reports. No `before` means it reports an empty database.
- `error`: the upgrade must fail with a message containing this text. `before` and `after` are then absent.
- `marker`: the version the database holds afterwards, checked after a failure too. No `marker` means it holds none.

`crlf/schema` has CRLF line endings on purpose; `.gitattributes` keeps them.
