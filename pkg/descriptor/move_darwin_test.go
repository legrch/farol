package descriptor

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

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
