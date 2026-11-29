//go:build darwin

package boot

import "golang.org/x/sys/unix"

// Duplicate the exact retained Computer descriptor while the profile lock also
// protects its full named-entry and physical-path recheck. Never reopen by path.
func duplicateComputerDescriptor(profile *QualifiedProfile) (int, NativeRoot, error) {
	return profile.retained().DuplicateComputer()
}

func closeStageDescriptor(fd int) error {
	if unix.Close(fd) != nil {
		return profileFailure(ProfileCleanupUnknown)
	}
	return nil
}
