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
	for name, want := range map[string]string{"taken": "first", "second": "second"} {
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
