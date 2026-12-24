//go:build unix && !darwin

package filesystem

import "testing"

func TestTheResolvedSpellingIsKept(t *testing.T) {
	if got, err := stored("/a/Codex"); got != "/a/Codex" || err != nil {
		t.Fatal(got, err)
	}
}
