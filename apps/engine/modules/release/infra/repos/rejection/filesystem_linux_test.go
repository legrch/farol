//go:build linux

package rejection

import (
	"errors"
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

func TestNativePublicationIsUnsupportedOffDarwin(t *testing.T) {
	if nativeSupported() {
		t.Fatal("the Darwin-only publication capability was reported here")
	}
	if err := publish(0, "any"); !errors.Is(err, unix.ENOTSUP) {
		t.Fatalf("publish returned %v, want ENOTSUP", err)
	}
}
