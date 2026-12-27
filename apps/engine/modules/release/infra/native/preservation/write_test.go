//go:build darwin || linux

package preservation

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestWriteFile(t *testing.T) {
	dir := t.TempDir()
	parent, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	item := entry{stat: unix.Stat_t{Mode: unix.S_IFREG | 0640, Nlink: 1, Size: 3}}
	stream := func(w io.Writer) ([32]byte, error) {
		_, e := w.Write([]byte("abc"))
		return sha256.Sum256([]byte("abc")), e
	}
	st, sum, err := writeFile(context.Background(), int(parent.Fd()), "file", item, func() error { return nil }, stream)
	if err != nil || st.Size != 3 || st.Mode&07777 != 0640 || sum != sha256.Sum256([]byte("abc")) {
		t.Fatalf("write: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "file"))
	if err != nil || string(b) != "abc" {
		t.Fatalf("content: %q %v", b, err)
	}
	if _, _, err = writeFile(context.Background(), int(parent.Fd()), "file", item, func() error { return nil }, stream); !errors.Is(err, errInventory) {
		t.Fatalf("existing: %v", err)
	}
	if b, _ = os.ReadFile(filepath.Join(dir, "file")); string(b) != "abc" {
		t.Fatal("existing changed")
	}
	short := func(w io.Writer) ([32]byte, error) {
		_, e := w.Write([]byte("a"))
		return sha256.Sum256([]byte("a")), e
	}
	if _, _, err = writeFile(context.Background(), int(parent.Fd()), "short", item, func() error { return nil }, short); !errors.Is(err, errInventory) {
		t.Fatalf("short: %v", err)
	}
	lost := errors.New("lost parent")
	calls := 0
	check := func() error {
		calls++
		if calls > 1 {
			return lost
		}
		return nil
	}
	if _, _, err = writeFile(context.Background(), int(parent.Fd()), "lost", item, check, stream); !errors.Is(err, lost) {
		t.Fatalf("lost: %v", err)
	}
	if b, err = os.ReadFile(filepath.Join(dir, "lost")); err != nil || len(b) != 0 {
		t.Fatalf("lost bytes: %q %v", b, err)
	}
	if _, _, err = writeFile(context.Background(), int(parent.Fd()), "../bad", item, func() error { return nil }, stream); !errors.Is(err, errInventory) {
		t.Fatalf("name: %v", err)
	}
}

func TestWriteLink(t *testing.T) {
	dir := t.TempDir()
	parent, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	item := entry{stat: unix.Stat_t{Mode: unix.S_IFLNK | 0777}, link: []byte("missing/target")}
	st, err := writeLink(context.Background(), int(parent.Fd()), "link", item, func() error { return nil })
	if err != nil || st.Mode&unix.S_IFMT != unix.S_IFLNK {
		t.Fatalf("link: %v", err)
	}
	target, err := os.Readlink(filepath.Join(dir, "link"))
	if err != nil || target != "missing/target" {
		t.Fatalf("target %q: %v", target, err)
	}
	if _, err = writeLink(context.Background(), int(parent.Fd()), "link", item, func() error { return nil }); !errors.Is(err, errInventory) {
		t.Fatalf("existing: %v", err)
	}
	lost := errors.New("lost")
	if _, err = writeLink(context.Background(), int(parent.Fd()), "other", item, func() error { return lost }); !errors.Is(err, lost) {
		t.Fatalf("check: %v", err)
	}
	if _, err = os.Lstat(filepath.Join(dir, "other")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected link: %v", err)
	}
}
