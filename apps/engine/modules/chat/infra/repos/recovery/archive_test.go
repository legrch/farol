//go:build darwin || linux

package recovery

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

// recoveryRoot is a disposable private directory under the test's temporary
// directory with its exact identity. Fixture limits: no profile, claim, lock
// holder or Farol state exists.
func recoveryRoot(t *testing.T, parent, name string) profile.Root {
	t.Helper()
	if parent == "" {
		var err error
		if parent, err = filepath.EvalSymlinks(t.TempDir()); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(parent, name)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	return statRoot(t, path)
}

func statRoot(t *testing.T, path string) profile.Root {
	t.Helper()
	var s unix.Stat_t
	if err := unix.Lstat(path, &s); err != nil {
		t.Fatal(err)
	}
	return profile.Root{
		Path:      path,
		ProfileID: "p1",
		Device:    uint64(s.Dev),
		Inode:     uint64(s.Ino),
		OwnerUID:  s.Uid,
		Mode:      0700,
	}
}

func writePrivate(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
}

func bindingOf(t *testing.T, path string) profile.Binding {
	t.Helper()
	r := statRoot(t, path)
	return profile.Binding{
		ProfileID: "p1",
		Root:      r.Path,
		Device:    r.Device,
		Inode:     r.Inode,
	}
}

func TestParentAndRefusePendingRequireThePrivateRoot(t *testing.T) {
	root := recoveryRoot(t, "", "go-core")
	binding := bindingOf(t, root.Path)
	fd, err := Parent(binding)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.Close(fd); err != nil {
		t.Fatal(err)
	}
	if err := RefusePending(binding); err != nil {
		t.Fatal("absent intent refused", err)
	}
	writePrivate(t, PendingPath(root.Path), "{}")
	if err := RefusePending(binding); err != domain.ErrHandoffRefused {
		t.Fatal("pending intent accepted", err)
	}
	other := binding
	other.Inode++
	if fd, err := Parent(other); err != domain.ErrHandoffRefused || fd != -1 {
		t.Fatal(fd, err)
	}
	if err := RefusePending(other); err != domain.ErrHandoffRefused {
		t.Fatal(err)
	}
	public := recoveryRoot(t, "", "public")
	if err := os.Chmod(public.Path, 0755); err != nil {
		t.Fatal(err)
	}
	if fd, err := Parent(bindingOf(t, public.Path)); err != domain.ErrHandoffRefused || fd != -1 {
		t.Fatal(fd, err)
	}
	if fd, err := Parent(profile.Binding{Root: filepath.Join(root.Path, "absent")}); err != domain.ErrHandoffRefused || fd != -1 {
		t.Fatal(fd, err)
	}
}
