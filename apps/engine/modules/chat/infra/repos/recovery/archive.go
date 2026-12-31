//go:build darwin || linux

package recovery

import (
	"errors"
	"os"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

// Parent opens the physical Go root that contains Chat.
// The caller owns and closes the returned descriptor.
func Parent(in profile.Binding) (fd int, err error) {
	fd, err = unix.Open(in.Root, profile.OpenFlags, 0)
	if err != nil {
		return -1, domain.ErrHandoffRefused
	}
	var s unix.Stat_t
	if unix.Fstat(fd, &s) != nil || uint64(s.Dev) != in.Device || s.Ino != in.Inode || s.Uid != uint32(os.Geteuid()) || uint32(s.Mode)&07777 != 0700 {
		unix.Close(fd)
		return -1, domain.ErrHandoffRefused
	}
	return fd, nil
}

// RefusePending refuses a profile whose pending intent exists or cannot be
// proven absent. Unresolved maintenance intent still fences every startup.
func RefusePending(binding profile.Binding) (resultErr error) {
	fd, err := Parent(binding)
	if err != nil {
		return err
	}
	defer func() {
		if unix.Close(fd) != nil {
			resultErr = domain.ErrHandoffUnknown
		}
	}()
	var s unix.Stat_t
	if !errors.Is(unix.Lstat(PendingPath(binding.Root), &s), unix.ENOENT) {
		return domain.ErrHandoffRefused
	}
	return nil
}
