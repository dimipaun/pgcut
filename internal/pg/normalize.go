package pg

import (
	"slices"
	"strings"
)

// Normalize turns a pg_dump into a sorted list of objects that compare equal when two
// databases have the same schema, whatever order the statements that built them ran in.
//
// pg_dump starts every object with a "-- Name: ..." comment header; that is where it is cut,
// which avoids parsing SQL (function bodies hold semicolons). The preamble, comments, SET
// lines and psql meta-commands are dropped, and a CREATE TABLE's column list is sorted,
// because a column added by a diff lands at the end of the table.
func Normalize(dump string) []string {
	var objs []string
	var cur []string
	started := false
	flush := func() {
		if len(cur) > 0 {
			objs = append(objs, normalizeObject(cur))
			cur = nil
		}
	}
	for _, line := range strings.Split(dump, "\n") {
		if strings.HasPrefix(line, "-- Name: ") {
			flush()
			started = true
			continue
		}
		t := strings.TrimSpace(line)
		if !started || t == "" || strings.HasPrefix(t, "--") || strings.HasPrefix(line, `\`) || strings.HasPrefix(line, "SET ") {
			continue
		}
		cur = append(cur, strings.TrimRight(line, " \t"))
	}
	flush()
	slices.Sort(objs)
	return objs
}

func normalizeObject(lines []string) string {
	if !strings.HasPrefix(lines[0], "CREATE TABLE ") || !strings.HasSuffix(lines[0], "(") || len(lines) < 3 {
		return strings.Join(lines, "\n")
	}
	end := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, ")") })
	if end < 0 {
		return strings.Join(lines, "\n")
	}
	cols := slices.Clone(lines[1:end])
	for i, l := range cols {
		cols[i] = strings.TrimSuffix(l, ",")
	}
	slices.Sort(cols)
	out := append([]string{lines[0]}, cols...)
	return strings.Join(append(out, lines[end:]...), "\n")
}

// Compare returns the objects only in a and only in b; both must be sorted.
func Compare(a, b []string) (onlyA, onlyB []string) {
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case j == len(b) || (i < len(a) && a[i] < b[j]):
			onlyA = append(onlyA, a[i])
			i++
		case i == len(a) || b[j] < a[i]:
			onlyB = append(onlyB, b[j])
			j++
		default:
			i++
			j++
		}
	}
	return onlyA, onlyB
}
