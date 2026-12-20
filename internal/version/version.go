// Package version parses and compares pgcut schema versions (FORMAT.md, section 1).
package version

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// MarkerPrefix starts the name of the table that records a database's schema version.
const MarkerPrefix = "SCHEMA_VERSION__"

// Pattern matches a version as it appears in file and table names.
const Pattern = `[0-9]{1,3}([._][0-9]{1,5}){1,2}`

var exact = regexp.MustCompile(`^` + Pattern + `$`)

// Version is MAJOR.MINOR[.REVISION]. A missing component counts as 0 when comparing.
type Version struct {
	parts []int
}

// Init is the version of a database that holds only the version marker.
var Init = MustParse("0.0.0")

// Parse reads a version with "." or "_" separators.
func Parse(s string) (Version, error) {
	if !exact.MatchString(s) {
		return Version{}, fmt.Errorf("invalid version %q", s)
	}
	fields := strings.FieldsFunc(s, func(r rune) bool { return r == '.' || r == '_' })
	parts := make([]int, len(fields))
	for i, f := range fields {
		parts[i], _ = strconv.Atoi(f) // the regexp guarantees digits that fit
	}
	return Version{parts}, nil
}

// MustParse is Parse for constants; it panics on a bad version.
func MustParse(s string) Version {
	v, err := Parse(s)
	if err != nil {
		panic(err)
	}
	return v
}

func (v Version) part(i int) int {
	if i < len(v.parts) {
		return v.parts[i]
	}
	return 0
}

// Compare returns -1, 0 or 1.
func (v Version) Compare(o Version) int {
	for i := range max(len(v.parts), len(o.parts)) {
		a, b := v.part(i), o.part(i)
		if a != b {
			if a < b {
				return -1
			}
			return 1
		}
	}
	return 0
}

// Next is the version a release cut produces: the last component plus one.
func (v Version) Next() Version {
	parts := append([]int(nil), v.parts...)
	parts[len(parts)-1]++
	return Version{parts}
}

func (v Version) join(sep string) string {
	s := make([]string, len(v.parts))
	for i, p := range v.parts {
		s[i] = strconv.Itoa(p)
	}
	return strings.Join(s, sep)
}

func (v Version) String() string { return v.join(".") }

// MarkerTable is the table name that records this version in a database.
func (v Version) MarkerTable() string { return MarkerPrefix + v.join("_") }
