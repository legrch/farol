//go:build darwin || linux

package staging

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// A pipe in a file's place is opened without waiting and judged as no file.
func TestAPipeIsNotWaitedFor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pipe")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || single(info) || !owned(info) {
		t.Fatal(info.Mode(), err)
	}
}

func TestCreateRefusesAHeldName(t *testing.T) {
	path := filepath.Join(t.TempDir(), "held")
	if err := os.Symlink(path+".target", path); err != nil {
		t.Fatal(err)
	}
	if file, err := create(path); err == nil {
		file.Close()
		t.Fatal("a link was followed")
	}
}
