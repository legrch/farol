//go:build darwin

package profile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func profileBase(t *testing.T) string { return t.TempDir() }

// The per-user temporary directory is qualifiable unless a caller redirects
// TMPDIR below a shared directory.
func unqualifiable(t *testing.T, err error) {
	t.Helper()
	t.Skipf("temporary directory ancestors are not qualifiable here: %v", err)
}

// On a case-folding volume the other spelling opens the same directory, and
// F_GETPATH still answers with the stored one. A case-sensitive volume has no
// such alias to open.
func TestProfileNativePhysicalPathKeepsTheStoredSpelling(t *testing.T) {
	binding := realProfile(t)
	other := filepath.Join(filepath.Dir(binding.Root), strings.ToUpper(filepath.Base(binding.Root)))
	if _, err := os.Lstat(other); err != nil {
		return
	}
	native := Native{}
	fd, err := native.OpenRoot()
	if err != nil {
		t.Fatal(err)
	}
	defer native.Close(fd)
	child, err := native.OpenDirectory(fd, other[1:])
	if err != nil {
		t.Fatal(err)
	}
	defer native.Close(child)
	if spelled, err := native.PhysicalPath(child); err != nil || spelled != binding.Root {
		t.Fatalf("alias spelled %q: %v", spelled, err)
	}
}

// Another spelling of HOME opens the same directory on a case-folding volume,
// but it would go on as a path of its own.
func TestAdmitHomeKeepsTheStoredSpelling(t *testing.T) {
	base, err := filepath.EvalSymlinks(profileBase(t))
	check(t, err)
	home := filepath.Join(base, "home")
	check(t, os.Mkdir(home, 0700))
	if err := AdmitHome(home); err != nil {
		unqualifiable(t, err)
	}
	other := filepath.Join(base, "HOME")
	if _, err := os.Lstat(other); err != nil {
		t.Skip("the volume tells the spellings apart")
	}
	refusedAs(t, AdmitHome(other), PathRefused)
}
