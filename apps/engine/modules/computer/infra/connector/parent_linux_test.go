package connector

import (
	"os"
	"testing"
)

func TestTheParentIsRootsStickyTemporaryDirectory(t *testing.T) {
	if connectorParent != "/tmp" || !qualifiedParent() {
		t.Fatal("the rule changed, or /tmp is not root's sticky directory")
	}
	info, err := os.Lstat(t.TempDir())
	if err != nil || stickyRoot(info) || stickyRoot(nil) {
		t.Fatal("a directory without the sticky bit was accepted", err)
	}
}
