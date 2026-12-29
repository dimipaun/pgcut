import { setTimeout as sleep } from "node:timers/promises";
import { fileURLToPath } from "node:url";
import { load, readChain, readText, type Repo, type Step } from "./repo.ts";
import { split } from "./splitter.ts";
import { compare, format, INIT, MARKER_PREFIX, markerTable, parse, type Version } from "./version.ts";

/** One connection to the database: a connected `Client` of `pg`, or a client checked out of its `Pool`. */
export interface Client {
  query(config: { text: string; values?: unknown[]; query_timeout?: number }): Promise<{ rows: any[] }>;
  on?(event: "error", listener: (error: Error) => void): unknown;
  off?(event: "error", listener: (error: Error) => void): unknown;
}

export interface Options {
  /** Receives progress messages. */
  log?: (message: string) => void;
}

/** What {@link apply} did. */
export interface Result {
  /** null for a database that was empty. */
  before: string | null;
  after: string;
}

type Log = (message: string) => void;

interface Connection {
  query(text: string, values?: unknown[]): Promise<{ rows: any[] }>;
}

/**
 * The longest timer Node has, about 24 days, and so no timeout: pg reads 0 as "use the client's". A client-side
 * timeout gives up on a query that the server is still running, and then the rollback and unlock are lost.
 */
const NO_TIMEOUT = 2 ** 31 - 1;

/** The advisory lock every pgcut runtime and the CLI take, so they exclude each other. */
const LOCK_KEY = 423746393673;

const CONCURRENT_INDEX =
  /^create\s+(?:unique\s+)?index\s+concurrently\s+(?:if\s+not\s+exists\s+)?((?:"[^"]+"|[\w$]+)(?:\.(?:"[^"]+"|[\w$]+))?)\s+on\b/i;

/**
 * Brings the database to the version that `schema.pgsql.sql` in `dir` declares, as FORMAT.md, sections 5 and
 * 6, describe. It holds the pgcut advisory lock throughout, so concurrent application starts are safe. A
 * failing segment of the upgrade is rolled back. A database newer than the declared version is left alone.
 *
 * The client must be one connection, with no transaction open and no other queries until this returns.
 */
export async function apply(client: Client, dir: string | URL, options: Options = {}): Promise<Result> {
  if (typeof (client as { totalCount?: unknown }).totalCount === "number") {
    throw new TypeError("pgcut needs one connection, not a Pool: pass the client from await pool.connect()");
  }
  const log = options.log ?? (() => {});
  const repo = await load(dir instanceof URL ? fileURLToPath(dir) : dir);
  const connection: Connection = {
    query: (text, values) => client.query({ text, values, query_timeout: NO_TIMEOUT }),
  };
  // A lost connection also rejects the running query, which is how it reaches the caller. Without a listener
  // the event would end the process first.
  const ignore = () => {};
  client.on?.("error", ignore);
  try {
    await lock(connection, log);
    try {
      return await applyLocked(connection, repo, log);
    } finally {
      // If this fails the connection is gone, and the lock with it; let the first error through.
      await connection.query("SELECT pg_advisory_unlock($1)", [LOCK_KEY]).catch(() => {});
    }
  } finally {
    client.off?.("error", ignore);
  }
}

/**
 * Polls instead of blocking in pg_advisory_lock: a blocked call is an open transaction, and the holder's
 * CREATE INDEX CONCURRENTLY waits for every open transaction to end, so the two would deadlock.
 */
async function lock(client: Connection, log: Log): Promise<void> {
  for (let ms = 50; ; ms = Math.min(ms * 2, 1000)) {
    const { rows } = await client.query("SELECT pg_try_advisory_lock($1)::text AS ok", [LOCK_KEY]);
    if (rows[0].ok === "true") return; // text, because an application can replace pg's boolean parser
    if (ms === 50) log("waiting for another process to finish its schema upgrade");
    await sleep(ms);
  }
}

async function applyLocked(client: Connection, repo: Repo, log: Log): Promise<Result> {
  const { required, fulls } = repo;
  await runPendingAfterCommit(client, log);

  let current = await currentVersion(client);
  const before = current && format(current);
  if (current === null) {
    if (await hasTables(client)) {
      throw new Error(`the database has tables but no ${MARKER_PREFIX} marker table`);
    }
    const full = fulls.findLast((f) => compare(f.version, required) <= 0);
    current = full?.version ?? INIT;
    // Check the rest of the way first: a snapshot loaded without its diffs would leave the database stuck.
    await readChain(repo, current, required);
    const sql = full ? await readText(full.path) : `CREATE TABLE "${markerTable(INIT)}" (id int);`;
    log(`empty database: loading the ${format(current)} schema`);
    await inTransaction(client, () => client.query(sql));
  }

  const cmp = compare(current, required);
  if (cmp >= 0) {
    log(
      cmp === 0
        ? `schema is at ${format(current)}`
        : `the database schema ${format(current)} is newer than the declared ${format(required)}; leaving it unchanged`,
    );
    return { before, after: format(current) };
  }
  if (fulls[0] && compare(current, fulls[0].version) < 0) {
    throw new Error(
      `the database schema ${format(current)} is older than the minimum supported ${format(fulls[0].version)}`,
    );
  }

  // Read and check everything before changing anything.
  const steps = await readChain(repo, current, required);
  log(`upgrading the schema from ${format(current)} to ${format(required)} (${steps.length} diffs)`);
  let segment: Step[] = [];
  for (const [i, step] of steps.entries()) {
    segment.push(step);
    const hasAfterCommit = step.afterCommit.trim() !== "";
    if (!hasAfterCommit && i < steps.length - 1) continue;
    await inTransaction(client, async () => {
      for (const s of segment) {
        log(`applying ${s.name}`);
        await client.query(s.main).catch(failed(s.name));
      }
      if (hasAfterCommit) await recordPending(client, step);
    });
    if (hasAfterCommit) await runAfterCommit(client, step.name, step.afterCommit, log);
    segment = [];
  }
  log(`schema is at ${format(required)}`);
  return { before, after: format(required) };
}

/** Says where an error came from; the driver's own error, with its code, is the cause. */
const failed = (where: string) => (e: Error): never => {
  throw new Error(`${where}: ${e.message}`, { cause: e });
};

async function inTransaction(client: Connection, work: () => Promise<unknown>): Promise<void> {
  await client.query("BEGIN");
  try {
    await work();
    await client.query("COMMIT");
  } catch (e) {
    await client.query("ROLLBACK").catch(() => {}); // e says what went wrong
    throw e;
  }
}

/** Reads the version marker; null means there is none. */
async function currentVersion(client: Connection): Promise<Version | null> {
  const { rows } = await client.query(
    `SELECT c.relname FROM pg_class c
     WHERE c.relkind IN ('r', 'p') AND pg_table_is_visible(c.oid)
     AND c.relname LIKE 'SCHEMA\\_VERSION\\_\\_%'`,
  );
  if (rows.length > 1) {
    throw new Error(
      `the database has more than one schema version marker: ${rows.map((r) => r.relname).join(", ")}`,
    );
  }
  return rows.length === 0 ? null : parse(rows[0].relname.slice(MARKER_PREFIX.length));
}

async function hasTables(client: Connection): Promise<boolean> {
  const { rows } = await client.query(
    `SELECT EXISTS (SELECT 1 FROM pg_class c
     WHERE c.relkind IN ('r', 'p') AND pg_table_is_visible(c.oid)
     AND c.relnamespace <> 'pg_catalog'::regnamespace)::text AS found`,
  );
  return rows[0].found === "true";
}

async function recordPending(client: Connection, step: Step): Promise<void> {
  await client.query(
    `CREATE SCHEMA IF NOT EXISTS pgcut;
     CREATE TABLE IF NOT EXISTS pgcut.after_commit (diff text PRIMARY KEY, statements text NOT NULL,
     recorded_at timestamptz NOT NULL DEFAULT now(), done_at timestamptz)`,
  );
  await client.query(
    `INSERT INTO pgcut.after_commit (diff, statements) VALUES ($1, $2)
     ON CONFLICT (diff) DO UPDATE SET statements = EXCLUDED.statements, done_at = NULL`,
    [step.name, step.afterCommit],
  );
}

/** Finishes what a process that died after its commit left behind, from the stored text. */
async function runPendingAfterCommit(client: Connection, log: Log): Promise<void> {
  const { rows } = await client.query("SELECT (to_regclass('pgcut.after_commit') IS NOT NULL)::text AS found");
  if (rows[0].found !== "true") return;
  const pending = await client.query(
    "SELECT diff, statements FROM pgcut.after_commit WHERE done_at IS NULL ORDER BY recorded_at, diff",
  );
  for (const { diff, statements } of pending.rows) {
    log(`resuming the after-commit part of ${diff}`);
    await runAfterCommit(client, diff, statements, log);
  }
}

/** Runs each statement on its own, outside a transaction, then marks the part done. */
async function runAfterCommit(client: Connection, diff: string, statements: string, log: Log): Promise<void> {
  for (const statement of split(statements)) {
    const index = CONCURRENT_INDEX.exec(statement)?.[1];
    if (index !== undefined) await dropInvalidIndex(client, index, log);
    log(`after commit of ${diff}: ${statement.split("\n", 1)[0]}`);
    await client.query(statement).catch(failed(`after commit of ${diff}`));
  }
  await client.query("UPDATE pgcut.after_commit SET done_at = now() WHERE diff = $1", [diff]);
}

/**
 * Removes the INVALID index a failed concurrent build leaves, which IF NOT EXISTS would skip.
 * shortcut: an unqualified name is resolved through search_path, not the table's schema; qualify the index
 * name in the diff when the table is outside search_path.
 */
async function dropInvalidIndex(client: Connection, index: string, log: Log): Promise<void> {
  const { rows } = await client.query(
    "SELECT 1 FROM pg_index WHERE indexrelid = to_regclass($1) AND NOT indisvalid",
    [index],
  );
  if (rows.length === 0) return;
  log(`dropping the invalid index ${index} left by an earlier failed build`);
  await client.query(`DROP INDEX CONCURRENTLY IF EXISTS ${index}`);
}
