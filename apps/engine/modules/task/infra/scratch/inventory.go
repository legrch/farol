//go:build darwin || linux

package scratch

import (
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

func (native) Empty(fd int) error {
	before, err := descriptor.Stat(fd)
	if err != nil {
		return profile.IOFailure(err)
	}
	if _, err := unix.Seek(fd, 0, 0); err != nil {
		return profile.IOFailure(err)
	}
	// Bound the inventory to four 4096-byte reads. Any entry beyond dot/dot-dot
	// refuses qualification. ReadDirent is getdents64 on the held descriptor on
	// Linux; its Darwin library adapter uses temporary directory streams
	// internally. This resource retains and checks closes of
	// its ORIGINAL descriptor pins. No stream opens are lifetime replacements.
	var buf [4096]byte
	ended := false
	for i := 0; i < 4; i++ {
		n, err := unix.ReadDirent(fd, buf[:])
		if err != nil {
			return profile.IOFailure(err)
		}
		if n == 0 {
			ended = true
			break
		}
		if n < 0 || n > len(buf) {
			return fail(Unavailable)
		}
		if err := decode(buf[:n]); err != nil {
			return err
		}
	}
	if !ended {
		return fail(Unavailable)
	}
	after, err := descriptor.Stat(fd)
	if err != nil {
		return profile.IOFailure(err)
	}
	if !descriptor.Same(before, after) || before.Uid != after.Uid || before.Mode != after.Mode || before.Mtim != after.Mtim || before.Ctim != after.Ctim {
		return fail(Changed)
	}
	return nil
}
