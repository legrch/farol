package sweep

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestMoveNeverReplaces(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"one", "two"} {
		if err := os.Mkdir(filepath.Join(root, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	directory, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = directory.Close() }()
	if err := move(int(directory.Fd()), "one", "two"); !errors.Is(err, unix.EEXIST) {
		t.Error("an empty folder was replaced", err)
	}
	if err := move(int(directory.Fd()), "one", "three"); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(root, "three")); err != nil {
		t.Error(err)
	}
}
