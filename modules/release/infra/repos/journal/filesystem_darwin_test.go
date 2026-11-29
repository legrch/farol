//go:build darwin

package journal

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func TestMetadataReportsTheMeasuredStat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "probe")
	if err := os.WriteFile(path, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	state, ok := metadata(info)
	if !ok {
		t.Fatal("a real file had no native stat")
	}
	s := info.Sys().(*syscall.Stat_t)
	if state.Inode != s.Ino || state.Size != 3 || state.UID != uint64(s.Uid) || state.Links != uint64(s.Nlink) || state.Mode != uint32(s.Mode) {
		t.Fatalf("metadata %+v does not match stat", state)
	}
}

func TestMetadataRefusesAnInfoWithoutNativeStat(t *testing.T) {
	if _, ok := metadata(fakeInfo{}); ok {
		t.Fatal("a synthetic FileInfo was accepted")
	}
}

type fakeInfo struct{ os.FileInfo }

func (fakeInfo) Sys() any { return nil }

func TestOpenFlagsNeverFollowSymlinksOrBlock(t *testing.T) {
	for name, flags := range map[string]int{"directory": directoryFlags(), "file": fileFlags(), "create": createFlags()} {
		if flags&unix.O_NOFOLLOW == 0 || flags&unix.O_CLOEXEC == 0 || flags&unix.O_NONBLOCK == 0 {
			t.Fatalf("%s flags %#x lack NOFOLLOW, CLOEXEC or NONBLOCK", name, flags)
		}
	}
	if directoryFlags()&unix.O_DIRECTORY == 0 {
		t.Fatal("directory flags do not demand a directory")
	}
	if createFlags()&(unix.O_CREAT|unix.O_EXCL) != unix.O_CREAT|unix.O_EXCL {
		t.Fatal("create flags do not demand exclusive creation")
	}
}

func TestRenamePublishesAbsentOnlyOnceAndReplacesOtherwise(t *testing.T) {
	dir := t.TempDir()
	parent, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("one", "1")
	if err := rename(parent, "one", true); err != nil {
		t.Fatal(err)
	}
	write("two", "2")
	if err := rename(parent, "two", true); !errors.Is(err, unix.EEXIST) {
		t.Fatalf("an absent-only rename over a record returned %v", err)
	}
	if err := rename(parent, "two", false); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, filename))
	if err != nil || string(got) != "2" {
		t.Fatalf("published bytes = %q, %v", got, err)
	}
}
