//go:build darwin

package filesystem

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// Pins the Darwin rename calls through real descriptors: the names resolve
// against the two given directories, the exclusive move carries RENAME_EXCL and
// RENAME_NOFOLLOW_ANY, and the exchange carries RENAME_SWAP alone.
func TestNativeMutationRenameFlags(t *testing.T) {
	base := t.TempDir()
	open := func(path string) int {
		t.Helper()
		fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = unix.Close(fd) })
		return fd
	}
	from, to := filepath.Join(base, "from"), filepath.Join(base, "to")
	for _, dir := range []string{from, filepath.Join(to, "deeper")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for path, text := range map[string]string{filepath.Join(from, "a"): "a", filepath.Join(to, "b"): "b", filepath.Join(to, "deeper", "c"): "c"} {
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("deeper", filepath.Join(to, "through")); err != nil {
		t.Fatal(err)
	}
	requireText := func(path, want string) {
		t.Helper()
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Fatalf("%s holds %q, want %q (%v)", path, got, want, err)
		}
	}
	fs, fromFD, toFD := nativeMutationFS(), open(from), open(to)

	if err := fs.moveExclusive(fromFD, "a", toFD, "b"); !errors.Is(err, unix.EEXIST) {
		t.Fatal("exclusive move replaced an existing name", err)
	}
	requireText(filepath.Join(from, "a"), "a")
	requireText(filepath.Join(to, "b"), "b")
	if err := fs.moveExclusive(fromFD, "a", toFD, "through/new"); !errors.Is(err, unix.ELOOP) {
		t.Fatal("exclusive move followed a link", err)
	}
	requireText(filepath.Join(from, "a"), "a")

	if err := fs.swap(fromFD, "a", toFD, "absent"); !errors.Is(err, unix.ENOENT) {
		t.Fatal("exchange with an absent name", err)
	}
	requireText(filepath.Join(from, "a"), "a")
	if err := fs.swap(fromFD, "a", toFD, "b"); err != nil {
		t.Fatal(err)
	}
	requireText(filepath.Join(from, "a"), "b")
	requireText(filepath.Join(to, "b"), "a")
	if err := fs.swap(fromFD, "a", toFD, "through/c"); err != nil {
		t.Fatal("exchange gained a no-follow flag", err)
	}
	requireText(filepath.Join(from, "a"), "c")

	if err := fs.moveExclusive(fromFD, "a", toFD, "moved"); err != nil {
		t.Fatal(err)
	}
	requireText(filepath.Join(to, "moved"), "c")
	if _, err := os.Lstat(filepath.Join(from, "a")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("exclusive move left the source", err)
	}
}
