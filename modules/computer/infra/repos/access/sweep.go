package access

import (
	"os"
	"regexp"

	"golang.org/x/sys/unix"
)

// The private names under which this store's writes make a file before it is
// published.
var unpublished = regexp.MustCompile(`^(?:\.computer-(?:access|transition|connection-check|connection-check-history|stop-prerequisite)-(?:[0-9a-f]{32}|first))\.tmp$`)

// sweep removes what a killed or failed write of this store left under its
// private name. The held lock makes this owner the only writer, so none is a
// write under way. Only a private file of exactly such a name goes: whatever
// else is there stays, for an exact inventory to refuse. A failure leaves the
// leftover, which every reader of the store passes by.
func (d *disk) sweep() {
	// The listing only names candidates: each is judged and removed through the
	// held directory.
	entries, err := os.ReadDir(d.root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		var info unix.Stat_t
		name := entry.Name()
		if !unpublished.MatchString(name) || unix.Fstatat(d.dir, name, &info, unix.AT_SYMLINK_NOFOLLOW) != nil ||
			!private(info, unix.S_IFREG, 0600) || info.Nlink != 1 {
			continue
		}
		_ = unix.Unlinkat(d.dir, name, 0)
	}
}
