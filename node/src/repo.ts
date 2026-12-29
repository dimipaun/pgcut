import { readdir, readFile } from "node:fs/promises";
import { join } from "node:path";
import { compare, format, MARKER_PREFIX, parse, PATTERN, type Version } from "./version.ts";

const SCHEMA_FILE = "schema.pgsql.sql";
const AFTER_COMMIT_MARKER = "-- pgcut:after-commit";
const FULL_NAME = new RegExp(`^schema-(${PATTERN})\\.pgsql\\.sql$`);
const DIFF_NAME = new RegExp(`^schema-diff-(${PATTERN})-(${PATTERN})\\.pgsql\\.sql$`);
const CREATE_MARKER = new RegExp(
  `create\\s+table\\s+(?:"?public"?\\.)?"${MARKER_PREFIX}(${PATTERN})"`,
  "gi",
);

export interface Full {
  version: Version;
  path: string;
}

export interface Diff {
  from: Version;
  to: Version;
  path: string;
}

/** A diff with its text, split at the after-commit marker (FORMAT.md, section 6). */
export interface Step {
  name: string;
  main: string;
  afterCommit: string;
}

/** A schema directory (FORMAT.md, section 2). */
export interface Repo {
  /** The version schema.pgsql.sql declares. */
  required: Version;
  /** Ascending. */
  fulls: Full[];
  /** Ascending by from, then to. */
  diffs: Diff[];
}

export async function load(dir: string): Promise<Repo> {
  const schema = await readText(join(dir, SCHEMA_FILE));
  const markers = [...schema.matchAll(CREATE_MARKER)];
  if (markers.length !== 1) {
    throw new Error(`${join(dir, SCHEMA_FILE)}: want exactly one ${MARKER_PREFIX} marker table, found ${markers.length}`);
  }
  const fulls: Full[] = [];
  for (const [name, path] of await files(join(dir, "full"))) {
    const m = FULL_NAME.exec(name);
    if (m) fulls.push({ version: parse(m[1]!), path });
  }
  const diffs: Diff[] = [];
  for (const [name, path] of await files(join(dir, "diff"))) {
    const m = DIFF_NAME.exec(name);
    if (m) diffs.push({ from: parse(m[1]!), to: parse(m[2]!), path });
  }
  fulls.sort((a, b) => compare(a.version, b.version));
  diffs.sort((a, b) => compare(a.from, b.from) || compare(a.to, b.to));
  return { required: parse(markers[0]![1]!), fulls, diffs };
}

/** Reads SQL; a file in another encoding is an error, not text with its characters replaced. */
export async function readText(path: string): Promise<string> {
  const bytes = await readFile(path);
  try {
    return new TextDecoder("utf-8", { fatal: true, ignoreBOM: true }).decode(bytes);
  } catch (e) {
    throw new Error(`${path}: not valid UTF-8`, { cause: e });
  }
}

async function files(dir: string): Promise<[name: string, path: string][]> {
  try {
    const entries = await readdir(dir, { withFileTypes: true });
    return entries.filter((e) => !e.isDirectory()).map((e) => [e.name, join(dir, e.name)]);
  } catch (e) {
    if ((e as NodeJS.ErrnoException).code === "ENOENT") return [];
    throw e;
  }
}

/** Reads and checks every diff that takes `from` to exactly `to` (FORMAT.md, section 4). */
export async function readChain(repo: Repo, from: Version, to: Version): Promise<Step[]> {
  const fail = (why: string) => new Error(`no diff chain from ${format(from)} to ${format(to)}: ${why}`);
  const chain: Diff[] = [];
  let at = from;
  for (const d of repo.diffs) {
    if (compare(d.from, from) < 0 || compare(d.to, to) > 0) continue;
    if (compare(d.from, at) !== 0) {
      throw fail(`gap at ${format(at)} (next diff starts at ${format(d.from)})`);
    }
    chain.push(d);
    at = d.to;
  }
  if (compare(at, to) !== 0) throw fail(`it ends at ${format(at)}`);
  return Promise.all(
    chain.map(async (d) => ({
      name: `${format(d.from)} -> ${format(d.to)}`,
      ...splitAfterCommit(await readText(d.path), d.path),
    })),
  );
}

function splitAfterCommit(body: string, path: string): { main: string; afterCommit: string } {
  const lines = body.split("\n");
  const isMarker = (l: string) => l.replace(/\r$/, "") === AFTER_COMMIT_MARKER;
  const at = lines.findIndex(isMarker);
  if (at < 0) return { main: body, afterCommit: "" };
  if (lines.findLastIndex(isMarker) !== at) {
    throw new Error(`${path}: more than one "${AFTER_COMMIT_MARKER}" line`);
  }
  return { main: lines.slice(0, at).join("\n"), afterCommit: lines.slice(at + 1).join("\n") };
}
