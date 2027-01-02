package descriptor

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// A move between two folders refuses a taken name with nothing moved, and
// takes a free one.
func TestMoveNewNeverReplacesAFile(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(from, "stage"), []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(to, "stage"), []byte("kept"), 0600); err != nil {
		t.Fatal(err)
	}
	// The temporary directory may be reached through a link.
	from, err := filepath.EvalSymlinks(from)
	if err != nil {
		t.Fatal(err)
	}
	if to, err = filepath.EvalSymlinks(to); err != nil {
		t.Fatal(err)
	}
	source, target := mustOpenDirectory(t, from), mustOpenDirectory(t, to)
	if MoveNew(source, "stage", target, "stage") == nil {
		t.Fatal("an occupied name was replaced")
	}
	if got, err := os.ReadFile(filepath.Join(to, "stage")); err != nil || string(got) != "kept" {
		t.Fatalf("%q %v", got, err)
	}
	if err := os.Remove(filepath.Join(to, "stage")); err != nil {
		t.Fatal(err)
	}
	if err := MoveNew(source, "stage", target, "stage"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(to, "stage")); err != nil || string(got) != "new" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestRenameNewNeverTakesATakenName(t *testing.T) {
	directory := t.TempDir()
	for _, name := range []string{"first", "second"} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	dir := mustOpenDirectory(t, directory)
	if err := RenameNew(dir, "first", "taken"); err != nil {
		t.Fatal(err)
	}
	if err := RenameNew(dir, "second", "taken"); !errors.Is(err, unix.EEXIST) {
		t.Fatal("a taken name was replaced", err)
	}
	for name, want := range map[string]string{
		"taken":  "first",
		"second": "second",
	} {
		if raw, err := os.ReadFile(filepath.Join(directory, name)); err != nil || string(raw) != want {
			t.Fatal(name, string(raw), err)
		}
	}
	// No link is followed on the way to the new name.
	if err := os.Mkdir(filepath.Join(directory, "deeper"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("deeper", filepath.Join(directory, "through")); err != nil {
		t.Fatal(err)
	}
	// The temporary directory may itself be reached through a link.
	resolved, err := filepath.EvalSymlinks(directory)
	if err != nil {
		t.Fatal(err)
	}
	if err := RenameNew(mustOpenDirectory(t, resolved), "second", "through/name"); !errors.Is(err, unix.ELOOP) {
		t.Fatal("a link was followed", err)
	}
}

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
	for path, text := range map[string]string{
		filepath.Join(from, "a"):         "a",
		filepath.Join(to, "b"):           "b",
		filepath.Join(to, "deeper", "c"): "c",
	} {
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
	fromFD, toFD := open(from), open(to)

	if err := MoveNew(fromFD, "a", toFD, "b"); !errors.Is(err, unix.EEXIST) {
		t.Fatal("exclusive move replaced an existing name", err)
	}
	requireText(filepath.Join(from, "a"), "a")
	requireText(filepath.Join(to, "b"), "b")
	if err := MoveNew(fromFD, "a", toFD, "through/new"); !errors.Is(err, unix.ELOOP) {
		t.Fatal("exclusive move followed a link", err)
	}
	requireText(filepath.Join(from, "a"), "a")

	if err := Exchange(fromFD, "a", toFD, "absent"); !errors.Is(err, unix.ENOENT) {
		t.Fatal("exchange with an absent name", err)
	}
	requireText(filepath.Join(from, "a"), "a")
	if err := Exchange(fromFD, "a", toFD, "b"); err != nil {
		t.Fatal(err)
	}
	requireText(filepath.Join(from, "a"), "b")
	requireText(filepath.Join(to, "b"), "a")
	if err := Exchange(fromFD, "a", toFD, "through/c"); err != nil {
		t.Fatal("exchange gained a no-follow flag", err)
	}
	requireText(filepath.Join(from, "a"), "c")

	if err := MoveNew(fromFD, "a", toFD, "moved"); err != nil {
		t.Fatal(err)
	}
	requireText(filepath.Join(to, "moved"), "c")
	if _, err := os.Lstat(filepath.Join(from, "a")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("exclusive move left the source", err)
	}
}
