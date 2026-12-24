//go:build darwin || linux

package admission

import (
	"time"

	"golang.org/x/sys/unix"
)

// Turn identities are unique per user turn, so a record only has to outlive any
// plausible host retry of its turn.
const retention = 30 * 24 * time.Hour

// sweep removes the records that are older than the retention. Every failure is
// left to the next repository: retention never blocks an admission.
func (r *Repository) sweep(records directory) {
	cutoff := r.clock.Now().Add(-retention)
	// A partial listing is still worth sweeping.
	entries, _ := records.file.Readdirnames(-1)
	for _, entry := range entries {
		if !named(entry) {
			continue
		}
		var stat unix.Stat_t
		if unix.Fstatat(records.descriptor(), entry, &stat, unix.AT_SYMLINK_NOFOLLOW) != nil ||
			uint32(stat.Mode)&unix.S_IFMT != unix.S_IFREG ||
			!time.Unix(stat.Mtim.Unix()).Before(cutoff) {
			continue
		}
		_ = r.system.unlinkat(records.descriptor(), entry, 0)
	}
}
