package sweep

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestOnlyARealFolderIsEntered(t *testing.T) {
	at := t.TempDir()
	if err := errors.Join(os.Mkdir(filepath.Join(at, "folder"), 0o700), os.Symlink("folder", filepath.Join(at, "link"))); err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(at)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close() }()
	fd, err := within(int(in.Fd()), "folder")
	if err != nil {
		t.Fatal(err)
	}
	_ = unix.Close(fd)
	if fd, err := within(int(in.Fd()), "link"); err == nil {
		t.Error("a link was followed", fd)
	}
}
