//go:build unix

package executable

import (
	"testing"
)

func TestAbsoluteRefusesRelativeAndNul(t *testing.T) {
	for path, want := range map[string]bool{
		"/a":      true,
		"/a b":    true,
		"a":       false,
		"./a":     false,
		"":        false,
		"/a\x00b": false,
	} {
		if Absolute(path) != want {
			t.Errorf("%q", path)
		}
	}
}
