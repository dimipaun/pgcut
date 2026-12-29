/** A schema version, its two or three components in order (FORMAT.md, section 1). */
export type Version = readonly number[];

/** Starts the name of the table that records a database's schema version. */
export const MARKER_PREFIX = "SCHEMA_VERSION__";

/** Matches a version as it appears in file and table names. */
export const PATTERN = "[0-9]{1,3}(?:[._][0-9]{1,5}){1,2}";

const EXACT = new RegExp(`^${PATTERN}$`);

/** The version of a database that holds only the version marker. */
export const INIT: Version = [0, 0, 0];

export function parse(s: string): Version {
  if (!EXACT.test(s)) throw new Error(`invalid version: ${JSON.stringify(s)}`);
  return s.split(/[._]/).map(Number);
}

/** Negative, zero or positive; a missing component counts as 0. */
export function compare(a: Version, b: Version): number {
  for (let i = 0; i < Math.max(a.length, b.length); i++) {
    const c = (a[i] ?? 0) - (b[i] ?? 0);
    if (c !== 0) return c;
  }
  return 0;
}

export const format = (v: Version): string => v.join(".");

/** The table name that records this version in a database. */
export const markerTable = (v: Version): string => MARKER_PREFIX + v.join("_");
