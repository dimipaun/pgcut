package repo

import (
	"fmt"
	"strings"
)

// AfterCommitMarker splits a diff into its main and after-commit parts (FORMAT.md, section 6).
const AfterCommitMarker = "-- pgcut:after-commit"

// HazardPrefix marks a statement the diff engine flagged; a reviewer must resolve it (FORMAT.md, section 7).
const HazardPrefix = "-- pgcut:hazard "

type Sections struct {
	Main, AfterCommit string
}

// SplitAfterCommit splits a diff body at the marker line, which may appear at most once.
func SplitAfterCommit(body string) (Sections, error) {
	lines := strings.SplitAfter(body, "\n")
	at := -1
	for i, l := range lines {
		if strings.TrimRight(l, "\r\n") == AfterCommitMarker {
			if at >= 0 {
				return Sections{}, fmt.Errorf("more than one %q line", AfterCommitMarker)
			}
			at = i
		}
	}
	if at < 0 {
		return Sections{Main: body}, nil
	}
	return Sections{
		Main:        strings.Join(lines[:at], ""),
		AfterCommit: strings.Join(lines[at+1:], ""),
	}, nil
}

// UnresolvedHazards returns the hazard lines a reviewer has not resolved yet.
func UnresolvedHazards(body string) []string {
	var out []string
	for _, l := range strings.Split(body, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), HazardPrefix) {
			out = append(out, strings.TrimSpace(l))
		}
	}
	return out
}
