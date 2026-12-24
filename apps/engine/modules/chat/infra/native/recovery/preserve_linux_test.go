package recovery

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// linkedArchiveCause is how the archive rename refuses a name behind a link:
// Linux takes one name only, so the path never reaches the kernel.
const linkedArchiveCause = unix.EINVAL

// profileParent is below the checkout, not the shared sticky /tmp, which no
// profile may have as an ancestor.
func profileParent(t *testing.T) string {
	t.Helper()
	below, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "..", "..", "..", "_output", "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(below, 0700); err != nil {
		t.Fatal(err)
	}
	made, err := os.MkdirTemp(below, "recovery-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(made); err != nil {
			t.Error(err)
		}
	})
	parent, err := filepath.EvalSymlinks(made)
	if err != nil {
		t.Fatal(err)
	}
	return parent
}

// A refusal here is a broken test host, and must not pass as a skip.
func unqualifiable(t *testing.T, err error) {
	t.Helper()
	t.Fatalf("the checkout's ancestors are not qualifiable: %v", err)
}
