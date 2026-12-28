package observation

import (
	"strings"
	"testing"
)

func TestCanonicalPathBounds(t *testing.T) {
	for _, path := range []string{"", "/", "relative", "/a/", "/a//b", "/a/../b", "/a/./b", "/a\\b", "/a\x00b", "/a\nb", "/" + strings.Repeat("a", 256), "/" + strings.Repeat("a/", 256) + "b"} {
		if CanonicalPath(path) {
			t.Errorf("accepted %q", path)
		}
	}
	for _, path := range []string{"/a", "/a b/é", "/a/.hidden"} {
		if !CanonicalPath(path) {
			t.Errorf("refused %q", path)
		}
	}
}
