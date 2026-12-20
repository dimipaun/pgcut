package io.github.dimipaun.pgcut;

import java.util.ArrayList;
import java.util.List;
import java.util.Locale;

/**
 * Splits SQL text into statements. It knows enough PostgreSQL lexing not to split inside strings, quoted
 * identifiers, dollar-quoted bodies, comments and BEGIN ATOMIC bodies. Every pgcut runtime splits the same
 * way; the shared cases are in the repository's testdata/split.
 */
public final class SqlSplitter {
    private SqlSplitter() {
    }

    /** Returns the statements in {@code sql}, trimmed and without their terminating semicolon. */
    public static List<String> split(String sql) {
        List<String> out = new ArrayList<>();
        int start = -1; // where the current statement starts, or -1 before its first token
        int atomic = 0; // nesting depth inside a BEGIN ATOMIC body
        int n = sql.length();
        int i = 0;
        while (i < n) {
            char c = sql.charAt(i);
            if (isSpace(c)) {
                i++;
                continue;
            }
            if (c == '-' && i + 1 < n && sql.charAt(i + 1) == '-') {
                while (i < n && sql.charAt(i) != '\n') {
                    i++;
                }
                continue;
            }
            if (c == '/' && i + 1 < n && sql.charAt(i + 1) == '*') {
                i = skipBlockComment(sql, i);
                continue;
            }
            if (c == ';' && atomic == 0) {
                if (start >= 0) {
                    out.add(sql.substring(start, i).strip());
                    start = -1;
                }
                i++;
                continue;
            }
            if (start < 0) {
                start = i;
            }
            if (c == '\'') {
                boolean escapes = i > 0 && (sql.charAt(i - 1) == 'E' || sql.charAt(i - 1) == 'e')
                        && (i < 2 || !isIdent(sql.charAt(i - 2)));
                i = skipQuoted(sql, i, '\'', escapes);
            } else if (c == '"') {
                i = skipQuoted(sql, i, '"', false);
            } else if (c == '$' && (i == 0 || !isIdent(sql.charAt(i - 1)))) {
                String tag = dollarTag(sql, i);
                if (tag != null) {
                    int end = sql.indexOf(tag, i + tag.length());
                    i = end < 0 ? n : end + tag.length();
                } else {
                    i++;
                }
            } else if (isIdentStart(c)) {
                int j = i;
                while (j < n && isIdent(sql.charAt(j))) {
                    j++;
                }
                switch (sql.substring(i, j).toUpperCase(Locale.ROOT)) {
                    case "BEGIN" -> {
                        if (atomic > 0 || "ATOMIC".equalsIgnoreCase(nextWord(sql, j))) {
                            atomic++;
                        }
                    }
                    case "CASE" -> {
                        if (atomic > 0) {
                            atomic++;
                        }
                    }
                    case "END" -> {
                        if (atomic > 0) {
                            atomic--;
                        }
                    }
                    default -> {
                    }
                }
                i = j;
            } else {
                i++;
            }
        }
        if (start >= 0) {
            String s = sql.substring(start).strip();
            if (!s.isEmpty()) {
                out.add(s);
            }
        }
        return out;
    }

    private static boolean isSpace(char c) {
        return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f';
    }

    private static boolean isIdentStart(char c) {
        return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80;
    }

    private static boolean isIdent(char c) {
        return isIdentStart(c) || (c >= '0' && c <= '9') || c == '$';
    }

    private static int skipBlockComment(String sql, int i) {
        int depth = 0;
        while (i < sql.length()) {
            if (sql.startsWith("/*", i)) {
                depth++;
                i += 2;
            } else if (sql.startsWith("*/", i)) {
                depth--;
                i += 2;
                if (depth == 0) {
                    return i;
                }
            } else {
                i++;
            }
        }
        return i;
    }

    private static int skipQuoted(String sql, int i, char q, boolean escapes) {
        for (i++; i < sql.length(); i++) {
            char c = sql.charAt(i);
            if (escapes && c == '\\') {
                i++;
            } else if (c == q) {
                if (i + 1 < sql.length() && sql.charAt(i + 1) == q) {
                    i++;
                    continue;
                }
                return i + 1;
            }
        }
        return i;
    }

    /** The $tag$ starting at {@code i}, or null if there is none. */
    private static String dollarTag(String sql, int i) {
        int j = i + 1;
        if (j < sql.length() && Character.isDigit(sql.charAt(j))) {
            return null; // $1 is a parameter
        }
        while (j < sql.length() && isIdent(sql.charAt(j)) && sql.charAt(j) != '$') {
            j++;
        }
        return j < sql.length() && sql.charAt(j) == '$' ? sql.substring(i, j + 1) : null;
    }

    private static String nextWord(String sql, int i) {
        while (i < sql.length()) {
            if (isSpace(sql.charAt(i))) {
                i++;
            } else if (sql.startsWith("--", i)) {
                while (i < sql.length() && sql.charAt(i) != '\n') {
                    i++;
                }
            } else if (sql.startsWith("/*", i)) {
                i = skipBlockComment(sql, i);
            } else {
                int j = i;
                while (j < sql.length() && isIdent(sql.charAt(j))) {
                    j++;
                }
                return sql.substring(i, j);
            }
        }
        return "";
    }
}
