package scan

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Both ways of matching a line answer alike.
func TestSearchPureReaderMatchesAsTheSliceDoes(t *testing.T) {
	long := strings.Repeat("a ", searchLongLine)
	lines := []string{"", "a", "abc abc", "xhit", "hit\xffhit", "\xff\xfe", "Ж🌊 hit", "a\rb", "  word  ", "\x00a", "\ufffd", long, long + "hit", "hit" + long, long + "\xff word"}
	patterns := []string{"", "^", "$", "^$", "a*", "x{0}", "hit", "^hit", "hit$", `\bword\b`, `\b`, "Ж|🌊", ".", "\ufffd", "a.{0,5}c", "(?i)HIT", "a$", "[^a ]+"}
	for _, pattern := range patterns {
		expression := regexp.MustCompile(pattern)
		for index, line := range lines {
			want := expression.FindIndex([]byte(line))
			got := expression.FindReaderIndex(&lineReader{
				line:  []byte(line),
				check: func() error { return nil },
			})
			if (want == nil) != (got == nil) || !slices.Equal(want, got) {
				t.Errorf("%q on line %d: %v over a reader, %v over the bytes", pattern, index, got, want)
			}
		}
	}
}
