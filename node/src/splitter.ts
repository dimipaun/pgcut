// The twin of internal/sqlsplit: keep the two in step (FORMAT.md, section 8).

const SPACE = /[ \t\n\r\f]/;
const IDENT_START = /[A-Za-z_\u0080-\uffff]/;
const IDENT = /[A-Za-z0-9_$\u0080-\uffff]/;

/**
 * Returns the statements in `sql`, trimmed and without their terminating semicolon. Text that holds only
 * comments and whitespace is not a statement.
 */
export function split(sql: string): string[] {
  const out: string[] = [];
  const n = sql.length;
  let start = -1; // where the current statement starts, or -1 before its first token
  let atomic = 0; // nesting depth inside a BEGIN ATOMIC body
  let i = 0;
  while (i < n) {
    const c = sql[i]!;
    const blank = skipBlank(sql, i);
    if (blank > i) {
      i = blank;
      continue;
    }
    if (c === ";" && atomic === 0) {
      if (start >= 0) out.push(sql.slice(start, i).trim());
      start = -1;
      i++;
      continue;
    }
    if (start < 0) start = i;
    if (c === "'") {
      const escapes = i > 0 && /[Ee]/.test(sql[i - 1]!) && (i < 2 || !IDENT.test(sql[i - 2]!));
      i = skipQuoted(sql, i, escapes);
    } else if (c === '"') {
      i = skipQuoted(sql, i, false);
    } else if (c === "$" && (i === 0 || !IDENT.test(sql[i - 1]!))) {
      const tag = dollarTag(sql, i);
      if (tag === "") {
        i++;
      } else {
        const end = sql.indexOf(tag, i + tag.length);
        i = end < 0 ? n : end + tag.length;
      }
    } else if (IDENT_START.test(c)) {
      const word = wordAt(sql, i);
      i += word.length;
      switch (word.toUpperCase()) {
        case "BEGIN":
          if (atomic > 0 || nextWord(sql, i).toUpperCase() === "ATOMIC") atomic++;
          break;
        case "CASE":
          if (atomic > 0) atomic++;
          break;
        case "END":
          if (atomic > 0) atomic--;
          break;
      }
    } else {
      i++;
    }
  }
  if (start >= 0) out.push(sql.slice(start).trim());
  return out;
}

/** The offset after one whitespace character or comment at i, or i if there is none. */
function skipBlank(sql: string, i: number): number {
  if (SPACE.test(sql[i]!)) return i + 1;
  if (sql.startsWith("--", i)) {
    const end = sql.indexOf("\n", i);
    return end < 0 ? sql.length : end;
  }
  if (!sql.startsWith("/*", i)) return i;
  // Block comments nest.
  let depth = 0;
  while (i < sql.length) {
    if (sql.startsWith("/*", i)) {
      depth++;
      i += 2;
    } else if (sql.startsWith("*/", i)) {
      depth--;
      i += 2;
      if (depth === 0) return i;
    } else {
      i++;
    }
  }
  return i;
}

/** The offset after the quoted text at i. A doubled quote is part of it; with escapes, so is `\x`. */
function skipQuoted(sql: string, i: number, escapes: boolean): number {
  const quote = sql[i];
  for (i++; i < sql.length; i++) {
    if (escapes && sql[i] === "\\") {
      i++;
    } else if (sql[i] === quote) {
      if (sql[i + 1] !== quote) return i + 1;
      i++;
    }
  }
  return sql.length;
}

/** The `$tag$` at i, or "" if there is none; `$1` is a parameter. */
function dollarTag(sql: string, i: number): string {
  let j = i + 1;
  if (j < sql.length && /[0-9]/.test(sql[j]!)) return "";
  while (j < sql.length && sql[j] !== "$" && IDENT.test(sql[j]!)) j++;
  return sql[j] === "$" ? sql.slice(i, j + 1) : "";
}

function wordAt(sql: string, i: number): string {
  let j = i;
  while (j < sql.length && IDENT.test(sql[j]!)) j++;
  return sql.slice(i, j);
}

/** The next word after i, past whitespace and comments. */
function nextWord(sql: string, i: number): string {
  while (i < sql.length) {
    const next = skipBlank(sql, i);
    if (next === i) return wordAt(sql, i);
    i = next;
  }
  return "";
}
