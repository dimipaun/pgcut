# pgcut

Brings a PostgreSQL database to the schema version your application was built for, when it starts.
The releases are cut with the [pgcut CLI](https://github.com/dimipaun/pgcut).

```sh
npm install pgcut pg
```

```ts
import pg from "pg";
import { apply } from "pgcut";

const client = new pg.Client();
await client.connect();
try {
  // db/schema.pgsql.sql, db/full/ and db/diff/, next to this file's parent directory
  const { before, after } = await apply(client, new URL("../db", import.meta.url), { log: console.log });
} finally {
  await client.end();
}
```

- `apply` takes one connection: a connected `Client`, or a client from `await pool.connect()`, not a `Pool`.
  It must have no transaction open, and nothing else may use it until `apply` returns.
- Several instances can start at once: an advisory lock lets one upgrade while the others wait.
- Each segment of the upgrade is one transaction; a failure rolls it back and rejects.
- A database newer than the application is left alone: `after` is then higher than the version you ship.
- Ship the schema directory with the application. Bundlers do not copy it.
- Through PgBouncer, connect with session pooling: the lock belongs to the session.

ESM, Node 22 or newer, no dependencies. MIT license.
