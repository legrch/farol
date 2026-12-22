package id

import (
	"regexp"
	"testing"
)

func TestEveryDrawIsFresh(t *testing.T) {
	shape := regexp.MustCompile(`^[0-9a-f]{16}$`)
	seen := map[string]bool{}
	for range 100 {
		drawn, err := Random{}.Draw()
		if err != nil || !shape.MatchString(drawn) || seen[drawn] {
			t.Fatalf("%q %v", drawn, err)
		}
		seen[drawn] = true
	}
}
