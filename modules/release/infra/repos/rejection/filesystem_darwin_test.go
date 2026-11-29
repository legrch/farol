//go:build darwin

package rejection

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestMetadataCopiesEveryStatField(t *testing.T) {
	got := metadata(unix.Stat_t{
		Dev: 7, Ino: 11, Mode: unix.S_IFDIR | 0o700, Uid: 501, Gid: 20, Nlink: 3, Size: 64,
		Mtim: unix.Timespec{Sec: 1700000001, Nsec: 2}, Ctim: unix.Timespec{Sec: 1700000003, Nsec: 4},
	})
	want := fingerprint{device: 7, inode: 11, links: 3, mode: unix.S_IFDIR | 0o700, uid: 501, gid: 20, size: 64,
		mtimeSec: 1700000001, mtimeNano: 2, ctimeSec: 1700000003, ctimeNano: 4}
	if got != want {
		t.Fatalf("metadata = %+v, want %+v", got, want)
	}
}

func TestNativePublicationIsSupportedAndNeverReplaces(t *testing.T) {
	if !nativeSupported() {
		t.Fatal("Darwin publication reported unsupported")
	}
	dir := t.TempDir()
	parent, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	fd := int(parent.Fd())
	for _, name := range []string{"one", "two"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := publish(fd, "one"); err != nil {
		t.Fatal(err)
	}
	if err := publish(fd, "two"); !errors.Is(err, unix.EEXIST) {
		t.Fatalf("a second publication returned %v, want EEXIST", err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, filename)); string(got) != "one" {
		t.Fatalf("the first record was replaced: %q", got)
	}
}
