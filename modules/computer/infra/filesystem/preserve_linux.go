package filesystem

import (
	"errors"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

const posixAccessList = "system.posix_acl_access"

type platformMetadata struct{}

func classifyAttribute(name string) attributeKind {
	switch {
	case strings.HasPrefix(name, "user."):
		return attributeDescribes
	// A signature or hash of the old content, which the kernel makes anew.
	case name == "security.ima" || name == "security.evm":
		return attributeSystem
	}
	// Access lists, security labels and file capabilities.
	return attributeGuards
}

// An immutable or append-only file cannot be renamed, so it cannot be
// replaced.
func inspectPlatform(fd int, _ *unix.Stat_t) (platformMetadata, error) {
	var s unix.Statx_t
	err := unix.Statx(fd, "", unix.AT_EMPTY_PATH, unix.STATX_TYPE, &s)
	if err != nil && !errors.Is(err, unix.ENOSYS) {
		return platformMetadata{}, notKept()
	}
	if err == nil && s.Attributes&(unix.STATX_ATTR_IMMUTABLE|unix.STATX_ATTR_APPEND) != 0 {
		return platformMetadata{}, notKept()
	}
	return platformMetadata{}, nil
}

func groupNamed(kept keptMetadata) bool {
	return slices.ContainsFunc(kept.attributes, func(a extendedAttribute) bool { return a.name == posixAccessList })
}

// keepPlatform takes off the access list that the directory's default gave the
// new file, when the old one had none.
func keepPlatform(fd int, kept keptMetadata) error {
	if groupNamed(kept) {
		return nil
	}
	err := unix.Fremovexattr(fd, posixAccessList)
	if err != nil && !errors.Is(err, unix.ENODATA) && !errors.Is(err, unix.ENOTSUP) {
		return notKept()
	}
	return nil
}

func sealPlatform(int, keptMetadata) error { return nil }

// A candidate is created with a mode that gives an inherited list nothing, and
// keep takes the list off before the mode is set.
func (nativeMutation) private(int) error { return nil }
