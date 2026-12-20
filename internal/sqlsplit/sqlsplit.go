// Package sqlsplit splits SQL text into statements the way every pgcut runtime must
// (testdata/split holds the shared cases). It knows enough PostgreSQL lexing to not split
// inside strings, quoted identifiers, dollar-quoted bodies, comments and BEGIN ATOMIC bodies.
package sqlsplit

import "strings"

// Split returns the statements in sql, trimmed and without their terminating semicolon.
// Text that holds only comments and whitespace is not a statement.
func Split(sql string) []string {
	var out []string
	start := -1 // byte offset where the current statement starts, or -1 before its first token
	atomic := 0 // nesting depth inside a BEGIN ATOMIC body
	n := len(sql)
	for i := 0; i < n; {
		c := sql[i]
		switch {
		case isSpace(c):
			i++
			continue
		case c == '-' && i+1 < n && sql[i+1] == '-':
			for i < n && sql[i] != '\n' {
				i++
			}
			continue
		case c == '/' && i+1 < n && sql[i+1] == '*':
			i = skipBlockComment(sql, i)
			continue
		case c == ';' && atomic == 0:
			if start >= 0 {
				out = append(out, strings.TrimSpace(sql[start:i]))
				start = -1
			}
			i++
			continue
		}
		if start < 0 {
			start = i
		}
		switch {
		case c == '\'':
			escapes := i > 0 && (sql[i-1] == 'E' || sql[i-1] == 'e') && (i < 2 || !isIdent(sql[i-2]))
			i = skipQuoted(sql, i, '\'', escapes)
		case c == '"':
			i = skipQuoted(sql, i, '"', false)
		case c == '$' && (i == 0 || !isIdent(sql[i-1])):
			if tag := dollarTag(sql, i); tag != "" {
				end := strings.Index(sql[i+len(tag):], tag)
				if end < 0 {
					i = n
				} else {
					i += len(tag) + end + len(tag)
				}
			} else {
				i++
			}
		case isIdentStart(c):
			j := i
			for j < n && isIdent(sql[j]) {
				j++
			}
			switch strings.ToUpper(sql[i:j]) {
			case "BEGIN":
				if atomic > 0 || strings.EqualFold(nextWord(sql, j), "ATOMIC") {
					atomic++
				}
			case "CASE":
				if atomic > 0 {
					atomic++
				}
			case "END":
				if atomic > 0 {
					atomic--
				}
			}
			i = j
		default:
			i++
		}
	}
	if start >= 0 {
		if s := strings.TrimSpace(sql[start:]); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }

func isIdentStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

func isIdent(c byte) bool { return isIdentStart(c) || c >= '0' && c <= '9' || c == '$' }

// skipBlockComment returns the offset after the (possibly nested) comment starting at i.
func skipBlockComment(sql string, i int) int {
	depth := 0
	for i < len(sql) {
		switch {
		case strings.HasPrefix(sql[i:], "/*"):
			depth++
			i += 2
		case strings.HasPrefix(sql[i:], "*/"):
			depth--
			i += 2
			if depth == 0 {
				return i
			}
		default:
			i++
		}
	}
	return i
}

// skipQuoted returns the offset after the quoted text starting at i. A doubled quote is part
// of the text; with escapes, so is a backslash-escaped character.
func skipQuoted(sql string, i int, q byte, escapes bool) int {
	for i++; i < len(sql); i++ {
		switch {
		case escapes && sql[i] == '\\':
			i++
		case sql[i] == q:
			if i+1 < len(sql) && sql[i+1] == q {
				i++
				continue
			}
			return i + 1
		}
	}
	return i
}

// dollarTag returns the $tag$ starting at i, or "" if there is none.
func dollarTag(sql string, i int) string {
	j := i + 1
	if j < len(sql) && sql[j] >= '0' && sql[j] <= '9' {
		return "" // $1 is a parameter
	}
	for j < len(sql) && isIdent(sql[j]) && sql[j] != '$' {
		j++
	}
	if j < len(sql) && sql[j] == '$' {
		return sql[i : j+1]
	}
	return ""
}

// nextWord returns the next word after offset i, skipping whitespace and comments.
func nextWord(sql string, i int) string {
	for i < len(sql) {
		switch {
		case isSpace(sql[i]):
			i++
		case strings.HasPrefix(sql[i:], "--"):
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
		case strings.HasPrefix(sql[i:], "/*"):
			i = skipBlockComment(sql, i)
		default:
			j := i
			for j < len(sql) && isIdent(sql[j]) {
				j++
			}
			return sql[i:j]
		}
	}
	return ""
}
