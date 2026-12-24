//go:build darwin || linux

package container

import (
	"os"
	"path/filepath"
	goruntime "runtime"
	"testing"
)

// temporaryParent is the system's shared temporary directory, whatever TMPDIR
// says; the connector makes its roots there.
func temporaryParent() string {
	if goruntime.GOOS == "darwin" {
		return "/private/tmp"
	}
	return "/tmp"
}

// profileFixtureParent is where a fixture whose profile is qualified lives: the
// user's temporary directory on Darwin. On Linux that is the shared sticky /tmp,
// which no profile may have as an ancestor, so it is below the checkout.
func profileFixtureParent(t *testing.T) string {
	t.Helper()
	parent := os.TempDir()
	if goruntime.GOOS == "linux" {
		parent = filepath.Join("..", "..", "_output", "tmp")
		if err := os.MkdirAll(parent, 0700); err != nil {
			t.Fatal(err)
		}
	}
	absolute, err := filepath.Abs(parent)
	if err != nil {
		t.Fatal(err)
	}
	physical, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		t.Fatal(err)
	}
	return physical
}
