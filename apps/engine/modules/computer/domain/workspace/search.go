// Package workspace defines the bounds of a workspace search and the failure of
// a workspace call that may cross the module boundary.
package workspace

import (
	"strings"
	"unicode/utf8"
)

const MaxMatches = 100

// PatternLimit preserves the unit of each request contract.
type PatternLimit uint8

const (
	Bytes PatternLimit = iota
	UTF16Units
)

// ValidPattern checks the request before either caller acquires authority.
func ValidPattern(pattern string, unit PatternLimit) bool {
	if pattern == "" || !utf8.ValidString(pattern) {
		return false
	}
	switch unit {
	case Bytes:
		if len(pattern) > 4096 {
			return false
		}
	case UTF16Units:
		units := 0
		for _, r := range pattern {
			units++
			if r > 0xffff {
				units++
			}
			if units > 4096 {
				return false
			}
		}
	default:
		return false
	}
	return printable(pattern, false)
}

// Match is one matching line.
type Match struct {
	Path      string
	Line      uint64
	Text      string
	Truncated bool
}

// ValidMatch checks a relative match within the requested subtree.
// The caller still verifies the path against its approved root.
func ValidMatch(scope, path string, line uint64, text string) bool {
	if path == "." || (scope != "." && path != scope && !strings.HasPrefix(path, scope+"/")) {
		return false
	}
	return line > 0 && line <= 1<<53-1 && utf8.ValidString(text) &&
		utf8.RuneCountInString(text) <= 500 && printable(text, true)
}

func printable(value string, allowTab bool) bool {
	for _, r := range value {
		if (r < 32 || r == 127) && !(allowTab && r == '\t') {
			return false
		}
	}
	return true
}
