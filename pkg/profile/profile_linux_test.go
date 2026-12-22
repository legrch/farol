package profile

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// profileBase is below the checkout, not the shared sticky /tmp, which no
// profile may have as an ancestor.
func profileBase(t *testing.T) string {
	t.Helper()
	parent, err := filepath.Abs(filepath.Join("..", "..", "_output", "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(parent, 0700); err != nil {
		t.Fatal(err)
	}
	outer, err := os.MkdirTemp(parent, "profile-")
	if err != nil {
		t.Fatal(err)
	}
	// Rows rename the base and leave it under the new name; removing what
	// encloses it takes that too.
	t.Cleanup(func() {
		if err := os.RemoveAll(outer); err != nil {
			t.Error(err)
		}
	})
	base := filepath.Join(outer, "base")
	if err := os.Mkdir(base, 0700); err != nil {
		t.Fatal(err)
	}
	return base
}

// A refusal here is a broken test host, and must not pass as a skip.
func unqualifiable(t *testing.T, err error) {
	t.Helper()
	t.Fatalf("the checkout's ancestors are not qualifiable: %v", err)
}

func TestProfileNativePhysicalPathTellsRemovedRenamedAndSuffixedApart(t *testing.T) {
	base, err := filepath.EvalSymlinks(profileBase(t))
	if err != nil {
		t.Fatal(err)
	}
	native := Native{}
	open := func(path string) int {
		t.Helper()
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		fd, err := unix.Open(path, OpenFlags, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { unix.Close(fd) })
		return fd
	}
	suffixed := filepath.Join(base, "kept (deleted)")
	if spelled, err := native.PhysicalPath(open(suffixed)); err != nil || spelled != suffixed {
		t.Fatalf("suffixed name: %q %v", spelled, err)
	}
	renamed := open(filepath.Join(base, "before"))
	if err := os.Rename(filepath.Join(base, "before"), filepath.Join(base, "after")); err != nil {
		t.Fatal(err)
	}
	if spelled, err := native.PhysicalPath(renamed); err != nil || spelled != filepath.Join(base, "after") {
		t.Fatalf("renamed directory: %q %v", spelled, err)
	}
	removed := open(filepath.Join(base, "gone"))
	if err := os.Remove(filepath.Join(base, "gone")); err != nil {
		t.Fatal(err)
	}
	spelled, err := native.PhysicalPath(removed)
	if spelled != "" {
		t.Fatalf("removed directory spelled %q", spelled)
	}
	requireProfileFailure(t, err, Unavailable)
}
