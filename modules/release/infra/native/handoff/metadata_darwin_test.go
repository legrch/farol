//go:build darwin

package handoff

import (
	"testing"

	"golang.org/x/sys/unix"
)

func TestMetadataCopiesEveryStatField(t *testing.T) {
	got := metadata(unix.Stat_t{
		Dev: 7, Ino: 11, Mode: unix.S_IFDIR | 0o700, Uid: 501, Gid: 20, Nlink: 3, Size: 64,
		Mtim: unix.Timespec{Sec: 1700000001, Nsec: 2}, Ctim: unix.Timespec{Sec: 1700000003, Nsec: 4},
	})
	want := fingerprint{device: 7, inode: 11, mode: unix.S_IFDIR | 0o700, uid: 501, gid: 20, links: 3, size: 64,
		mtimeSec: 1700000001, mtimeNano: 2, ctimeSec: 1700000003, ctimeNano: 4}
	if got != want {
		t.Fatalf("metadata = %+v, want %+v", got, want)
	}
	if !got.directory() {
		t.Fatal("a directory mode was not reported as a directory")
	}
}
