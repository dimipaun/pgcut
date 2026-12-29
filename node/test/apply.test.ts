import assert from "node:assert/strict";
import { randomBytes } from "node:crypto";
import { cpSync, existsSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test, type TestContext } from "node:test";
import { setTimeout as sleep } from "node:timers/promises";
import { fileURLToPath } from "node:url";
import pg from "pg";
import { apply, type Client } from "../src/index.ts";
import { markerTable, parse } from "../src/version.ts";

// Runs against a real PostgreSQL. PGCUT_TEST_DSN names a database the tests can create scratch databases from.
const dsn = process.env.PGCUT_TEST_DSN;
const skip = dsn ? false : "PGCUT_TEST_DSN is not set";
const basic = new URL("../../testdata/runtime/basic/", import.meta.url);
const cases = new URL("../../testdata/runtime/cases/", import.meta.url);

/** Returns a function that opens connections to a new, empty database. */
async function scratch(t: TestContext): Promise<(config?: pg.ClientConfig) => Promise<pg.Client>> {
  const name = "pgcut_test_" + randomBytes(6).toString("hex");
  const admin = new pg.Client(dsn);
  await admin.connect();
  await admin.query(`CREATE DATABASE ${name}`);
  const open: pg.Client[] = [];
  t.after(async () => {
    await Promise.all(open.map((c) => c.end()));
    await admin.query(`DROP DATABASE IF EXISTS ${name} WITH (FORCE)`);
    await admin.end();
  });
  const url = new URL(dsn!);
  url.pathname = "/" + name;
  return async (config) => {
    const c = new pg.Client({ connectionString: url.href, ...config });
    await c.connect();
    open.push(c);
    return c;
  };
}

async function marker(c: pg.Client): Promise<string | null> {
  const { rows } = await c.query(
    "SELECT string_agg(relname, ',') AS m FROM pg_class WHERE relname LIKE 'SCHEMA\\_VERSION\\_\\_%'",
  );
  return rows[0].m;
}

const read = (name: string, dir: URL) => readFileSync(new URL(name, dir), "utf8");

// The scenarios shared with the other runtimes (testdata/runtime/README.md).
const names = readdirSync(cases);
assert.ok(names.length > 0, "no cases");
for (const name of names) {
  test(`case ${name}`, { skip }, async (t) => {
    const dir = new URL(name + "/", cases);
    const want: Record<string, string | undefined> = Object.fromEntries(
      read("expected.properties", dir).trim().split("\n").map((l) => l.trim().split(/=(.*)/).slice(0, 2)),
    );
    const c = await (await scratch(t))();
    if (existsSync(new URL("before.sql", dir))) await c.query(read("before.sql", dir));
    const schema = new URL("schema/", dir);
    const run = apply(c, fileURLToPath(existsSync(schema) ? schema : basic));
    if (want.error !== undefined) {
      const text = want.error;
      await assert.rejects(run, (e: Error) => e.message.includes(text) || assert.fail(e));
    } else {
      assert.deepEqual(await run, { before: want.before ?? null, after: want.after });
    }
    assert.equal(await marker(c), want.marker === undefined ? null : markerTable(parse(want.marker)));
    if (existsSync(new URL("check.sql", dir))) {
      const { rows } = await c.query({ text: read("check.sql", dir), rowMode: "array" });
      assert.deepEqual(rows, [[true]]);
    }
  });
}

test("concurrent starts upgrade once", { skip }, async (t) => {
  const open = await scratch(t);
  const clients = await Promise.all([open(), open(), open(), open()]);
  await clients[0].query(read("full/schema-1.0.0.pgsql.sql", basic));
  const results = await Promise.all(clients.map((c) => apply(c, fileURLToPath(basic))));
  assert.equal(results.filter((r) => r.before !== r.after).length, 1);
  assert.equal(await marker(clients[0]), "SCHEMA_VERSION__1_0_3");
});

test("takes a file: URL, reports progress and releases the lock", { skip }, async (t) => {
  const open = await scratch(t);
  const log: string[] = [];
  await apply(await open(), basic, { log: (m) => log.push(m) });
  assert.deepEqual(log, ["empty database: loading the 1.0.3 schema", "schema is at 1.0.3"]);
  // The first connection is still open, so this would wait forever had it kept the lock.
  assert.deepEqual(await apply(await open(), basic), { before: "1.0.3", after: "1.0.3" });
});

test("works on a client checked out of a pool", { skip }, async (t) => {
  const { database } = await (await scratch(t))();
  const url = new URL(dsn!);
  url.pathname = "/" + database;
  const pool = new pg.Pool({ connectionString: url.href });
  const c = await pool.connect();
  try {
    assert.deepEqual(await apply(c, basic), { before: null, after: "1.0.3" });
  } finally {
    c.release();
    await pool.end();
  }
});

test("refuses a pool", async () => {
  await assert.rejects(apply(new pg.Pool(), basic), /Pool/);
});

test("a missing schema file is named", async () => {
  const c: Client = { query: () => assert.fail("must not touch the database") };
  await assert.rejects(apply(c, new URL("nope/", basic)), /schema\.pgsql\.sql/);
});

/** The basic schema, its first diff replaced by `body`. */
function withFirstDiff(t: TestContext, body: string | Uint8Array): string {
  const dir = mkdtempSync(join(tmpdir(), "pgcut-"));
  t.after(() => rmSync(dir, { recursive: true }));
  cpSync(fileURLToPath(basic), dir, { recursive: true });
  writeFileSync(join(dir, "diff/schema-diff-1.0.0-1.0.1.pgsql.sql"), body);
  return dir;
}

const firstDiff = read("diff/schema-diff-1.0.0-1.0.1.pgsql.sql", basic);

// Without a listener, pg's "error" event would end the process instead of rejecting.
test("a lost connection rejects with the error that started it", { skip }, async (t) => {
  const c = await (await scratch(t))();
  await c.query(read("full/schema-1.0.0.pgsql.sql", basic));
  const dir = withFirstDiff(t, "SELECT pg_terminate_backend(pg_backend_pid());");
  await assert.rejects(apply(c, dir), (e: Error) => {
    assert.match(e.message, /^1\.0\.0 -> 1\.0\.1: terminating connection/);
    assert.equal((e.cause as { code?: string }).code, "57P01");
    return true;
  });
  assert.equal(c.listenerCount("error"), 0);
});

test("a client's query_timeout does not abandon a slow diff", { skip }, async (t) => {
  const open = await scratch(t);
  const c = await open({ query_timeout: 200 });
  await c.query(read("full/schema-1.0.0.pgsql.sql", basic));
  const dir = withFirstDiff(t, firstDiff + "SELECT pg_sleep(0.6);");
  assert.deepEqual(await apply(c, dir), { before: "1.0.0", after: "1.0.3" });
});

test("waits for the lock whatever the client's type parsers return", { skip }, async (t) => {
  const open = await scratch(t);
  const holder = await open();
  await holder.query("SELECT pg_advisory_lock(423746393673)");
  const c = await open({ types: { getTypeParser: () => (v: unknown) => v } as pg.CustomTypesConfig });
  const run = apply(c, basic);
  assert.equal(await Promise.race([run.catch(() => "failed"), sleep(300, "waiting")]), "waiting");
  await holder.query("SELECT pg_advisory_unlock(423746393673)");
  assert.deepEqual(await run, { before: null, after: "1.0.3" });
});

test("rejects a schema file that is not UTF-8", { skip }, async (t) => {
  const c = await (await scratch(t))();
  await c.query(read("full/schema-1.0.0.pgsql.sql", basic));
  const dir = withFirstDiff(t, Buffer.from(firstDiff + "-- caf\u00e9\n", "latin1"));
  await assert.rejects(apply(c, dir), /schema-diff-1\.0\.0-1\.0\.1\.pgsql\.sql: not valid UTF-8/);
  assert.equal(await marker(c), "SCHEMA_VERSION__1_0_0");
});
