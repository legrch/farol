package filesystem

import (
	"golang.org/x/sys/unix"

	"github.com/legrch/farol/pkg/profile"
)

// stored is the kernel's own spelling of a resolved file. A link may spell its
// target in another case, which the resolution of names keeps.
func stored(resolved string) (string, error) {
	// Not blocking: a name swapped for a pipe must not hold the open.
	descriptor, err := unix.Open(resolved, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", err
	}
	defer unix.Close(descriptor)
	return profile.Native{}.PhysicalPath(descriptor)
}
