//go:build darwin || linux

package descriptor

import (
	"testing"

	"golang.org/x/sys/unix"
)

// Every field gets a distinct value, so a dropped or crossed one cannot pass the
// identity comparisons that read a fingerprint.
func TestDescribeKeepsEveryStatFieldInPlace(t *testing.T) {
	got := Describe(unix.Stat_t{Dev: 2, Ino: 3, Mode: 4, Nlink: 5, Uid: 6, Gid: 7, Size: 8, Mtim: unix.Timespec{Sec: 9, Nsec: 10}, Ctim: unix.Timespec{Sec: 11, Nsec: 12}})
	want := Fingerprint{Device: 2, Inode: 3, Mode: 4, UID: 6, GID: 7, Links: 5, Size: 8, MtimeSec: 9, MtimeNano: 10, CtimeSec: 11, CtimeNano: 12}
	if got != want {
		t.Fatalf("Describe = %+v, want %+v", got, want)
	}
}
