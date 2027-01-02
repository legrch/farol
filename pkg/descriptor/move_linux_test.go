package descriptor

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// The Linux rename through real descriptors: no replacement, a true exchange,
// and nothing but a single name against a pinned directory.
func TestRenameTakesOneNameAgainstAPinnedDirectory(t *testing.T) {
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "deeper"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b", "deeper/c"} {
		if err := os.WriteFile(filepath.Join(base, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	fd, err := unix.Open(base, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	requireText := func(name, want string) {
		t.Helper()
		if got, err := os.ReadFile(filepath.Join(base, name)); err != nil || string(got) != want {
			t.Fatalf("%s holds %q, want %q (%v)", name, got, want, err)
		}
	}
	for _, longer := range []string{"deeper/c", "deeper/new", "..", ".", ""} {
		if err := Rename(fd, "a", fd, longer, unix.RENAME_NOREPLACE); !errors.Is(err, unix.EINVAL) {
			t.Fatalf("renamed to %q: %v", longer, err)
		}
		if err := Rename(fd, longer, fd, "new", unix.RENAME_NOREPLACE); !errors.Is(err, unix.EINVAL) {
			t.Fatalf("renamed from %q: %v", longer, err)
		}
	}
	if err := Rename(fd, "a", fd, "b", unix.RENAME_NOREPLACE); !errors.Is(err, unix.EEXIST) {
		t.Fatal("an exclusive rename replaced a name", err)
	}
	requireText("a", "a")
	requireText("b", "b")
	requireText("deeper/c", "deeper/c")
	if err := Rename(fd, "a", fd, "b", unix.RENAME_EXCHANGE); err != nil {
		t.Fatal(err)
	}
	requireText("a", "b")
	requireText("b", "a")
	if err := Rename(fd, "a", fd, "moved", unix.RENAME_NOREPLACE); err != nil {
		t.Fatal(err)
	}
	requireText("moved", "b")
}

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
	if err := RenameNew(dir, "second", "deeper/name"); !errors.Is(err, unix.EINVAL) {
		t.Fatal("more than one name was taken", err)
	}
}

// The answer of a kernel without renameat2 is injected: no such kernel is
// available to a test.
func TestUnimplementedRenameIsUnsupported(t *testing.T) {
	if err := Unimplemented(unix.ENOSYS); err != unix.ENOTSUP {
		t.Fatal(err)
	}
	if err := Unimplemented(unix.EIO); !errors.Is(err, unix.EIO) {
		t.Fatal("another failure was rewritten", err)
	}
	if err := Unimplemented(nil); err != nil {
		t.Fatal(err)
	}
}

// The Linux rename calls through real descriptors: no replacement, a true
// exchange, and nothing but a single name against a pinned directory.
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
	for _, rename := range []func(int, string, int, string) error{MoveNew, Exchange} {
		for _, longer := range []string{"deeper/c", "deeper/new", "..", ".", ""} {
			if err := rename(fromFD, "a", toFD, longer); !errors.Is(err, unix.EINVAL) {
				t.Fatalf("renamed to %q: %v", longer, err)
			}
			if err := rename(toFD, longer, fromFD, "a"); !errors.Is(err, unix.EINVAL) {
				t.Fatalf("renamed from %q: %v", longer, err)
			}
		}
	}
	if err := Exchange(fromFD, "a", toFD, "absent"); !errors.Is(err, unix.ENOENT) {
		t.Fatal("exchange with an absent name", err)
	}
	requireText(filepath.Join(from, "a"), "a")
	requireText(filepath.Join(to, "b"), "b")
	requireText(filepath.Join(to, "deeper", "c"), "c")

	if err := Exchange(fromFD, "a", toFD, "b"); err != nil {
		t.Fatal(err)
	}
	requireText(filepath.Join(from, "a"), "b")
	requireText(filepath.Join(to, "b"), "a")
	if err := MoveNew(fromFD, "a", toFD, "moved"); err != nil {
		t.Fatal(err)
	}
	requireText(filepath.Join(to, "moved"), "b")
	if _, err := os.Lstat(filepath.Join(from, "a")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("exclusive move left the source", err)
	}
}
