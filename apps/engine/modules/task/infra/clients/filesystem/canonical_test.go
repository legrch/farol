package filesystem

import "testing"

func TestCanonicalPaths(t *testing.T) {
	if !Canonical("/a/b") || Canonical("/") || Canonical("a/b") || Canonical("/a/../b") || Canonical("/a/") {
		t.Fatal("canonical")
	}
}
