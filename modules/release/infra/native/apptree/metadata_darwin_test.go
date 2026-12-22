//go:build darwin

package apptree

import (
	"testing"

	"golang.org/x/sys/unix"
)

// Every field gets a distinct value, so a dropped or crossed one cannot pass the
// identity comparisons that read this fingerprint.
func TestMetadataKeepsEveryStatFieldInPlace(t *testing.T) {
	got := metadata(unix.Stat_t{Dev: 2, Ino: 3, Mode: 4, Nlink: 5, Uid: 6, Gid: 7, Size: 8})
	want := fingerprint{device: 2, inode: 3, mode: 4, uid: 6, gid: 7, links: 5, size: 8}
	if got != want {
		t.Fatalf("metadata = %+v, want %+v", got, want)
	}
}
