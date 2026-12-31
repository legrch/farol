//go:build darwin || linux

package durable

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func hold(t *testing.T) (*Dir, string) {
	t.Helper()
	path := filepath.Join(real(t), "held")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	dir, err := Hold(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dir.Close() })
	return dir, path
}

func TestHoldTakesOnlyADirectory(t *testing.T) {
	_, path := hold(t)
	file, link := filepath.Join(path, "file"), filepath.Join(path, "link")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	for _, other := range []string{file, link, filepath.Join(path, "absent")} {
		if dir, err := Hold(other); dir != nil || err == nil {
			t.Fatal(other, "was held")
		}
	}
}

func TestDirWorksOnTheNamesOfTheHeldDirectory(t *testing.T) {
	dir, path := hold(t)
	created, err := dir.Create("first")
	if err != nil {
		t.Fatal(err)
	}
	if err := Write(created, []byte("content"), created.Sync); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(dir.Rename("first", "second"), dir.Sync()); err != nil {
		t.Fatal(err)
	}
	info, err := dir.Stat("second")
	if err != nil || info.Size != 7 {
		t.Fatal(info.Size, err)
	}
	if _, err := dir.Stat("first"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	opened, err := dir.Open("second", unix.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(opened)
	if err := errors.Join(err, opened.Close()); err != nil || string(data) != "content" {
		t.Fatal(string(data), err)
	}
	// A link is neither followed by Stat nor opened.
	if err := os.Symlink("second", filepath.Join(path, "link")); err != nil {
		t.Fatal(err)
	}
	if info, err := dir.Stat("link"); err != nil || info.Mode&unix.S_IFMT != unix.S_IFLNK {
		t.Fatal(info.Mode, err)
	}
	if _, err := dir.Open("link", unix.O_RDONLY, 0); !errors.Is(err, unix.ELOOP) {
		t.Fatal(err)
	}
	// A pipe is opened at once, for the caller to judge.
	if err := unix.Mkfifo(filepath.Join(path, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	pipe, err := dir.Open("pipe", unix.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(pipe.Close(), dir.Remove("second")); err != nil {
		t.Fatal(err)
	}
	if _, err := dir.Stat("second"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestDirNamedRefusesAMovedDirectory(t *testing.T) {
	dir, path := hold(t)
	if err := dir.Named(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+"-moved"); err != nil {
		t.Fatal(err)
	}
	if err := dir.Named(); !errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrMoved) {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := dir.Named(); !errors.Is(err, ErrMoved) {
		t.Fatal(err)
	}
}

func TestDirCloseGivesUpItsLock(t *testing.T) {
	dir, path := hold(t)
	other, err := Hold(path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := unix.Flock(dir.Fd(), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if err := unix.Flock(other.Fd(), unix.LOCK_EX|unix.LOCK_NB); !errors.Is(err, unix.EWOULDBLOCK) {
		t.Fatal(err)
	}
	if err := dir.Close(); err != nil {
		t.Fatal(err)
	}
	if err := unix.Flock(other.Fd(), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
}
