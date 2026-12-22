//go:build darwin || linux

package stage

import (
	"golang.org/x/sys/unix"

	"github.com/legrch/farol/pkg/profile"
)

// Duplicate the exact retained Computer descriptor while the profile lock also
// protects its full named-entry and physical-path recheck. Never reopen by path.
func duplicateDescriptor(qualified *profile.Qualified) (int, profile.Root, error) {
	return qualified.DuplicateComputer()
}

func closeDescriptor(fd int) error {
	if unix.Close(fd) != nil {
		return profile.Fail(profile.CleanupUnknown)
	}
	return nil
}
