package resume

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTheMarkIsHeldUntilReleased(t *testing.T) {
	root := filepath.Join(t.TempDir(), "computer-authority")
	mark := New(root)
	if held, err := mark.Held(); held || err != nil {
		t.Fatal("a root that is not there", held, err)
	}
	if err := mark.Release(); err != nil {
		t.Fatal("nothing to release", err)
	}
	for range 2 {
		if err := mark.Hold(); err != nil {
			t.Fatal(err)
		}
	}
	// Another process of the same root reads it.
	if held, err := New(root).Held(); !held || err != nil {
		t.Fatal(held, err)
	}
	info, err := os.Lstat(filepath.Join(root, name))
	if err != nil || info.Mode().Perm() != 0o600 || info.Size() != 0 {
		t.Fatal(info, err)
	}
	if err := mark.Release(); err != nil {
		t.Fatal(err)
	}
	if held, err := mark.Held(); held || err != nil {
		t.Fatal("released", held, err)
	}
}

func TestAMarkThatCannotBeReadIsNotAbsent(t *testing.T) {
	root := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(root, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if held, err := New(root).Held(); held || err == nil {
		t.Fatal(held, err)
	}
	if err := New(root).Hold(); err == nil {
		t.Fatal("a mark left under a file")
	}
}
