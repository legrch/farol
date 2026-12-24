package install

import (
	"errors"
	"os"
	"strconv"
	"syscall"

	installdomain "github.com/legrch/farol/apps/engine/modules/release/domain/install"
	"golang.org/x/sys/unix"
)

// Files is the filesystem of the install swap. The zero value places into
// /Applications.
type Files struct {
	// applications replaces /Applications in this package's tests only.
	applications string
	// flush replaces the fsync of one staged file, and of the custody record, in
	// this package's tests only.
	flush func(*os.File) error
}

func (f Files) applicationsDirectory() string {
	if f.applications == "" {
		return "/Applications"
	}
	return f.applications
}

// PrivateDirectory refuses anything but a 0700 directory of this user.
func (Files) PrivateDirectory(path string) error { return privateDirectory(path) }

// EmptySlot refuses an occupied slot, a link included, and a slot whose
// absence cannot be observed.
func (Files) EmptySlot(path string) error {
	_, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return installdomain.New(installdomain.SlotUnavailable)
	}
	return installdomain.New(installdomain.OccupiedSlotUnsupported)
}

func privateDirectory(path string) error {
	s, err := os.Lstat(path)
	if err != nil || !s.IsDir() || s.Mode()&os.ModeSymlink != 0 || s.Mode().Perm() != 0700 {
		return installdomain.New(installdomain.PrivateDirectoryInvalid)
	}
	st, ok := s.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uint32(os.Geteuid()) {
		return installdomain.New(installdomain.PrivateDirectoryInvalid)
	}
	return nil
}

func openDirectory(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, installdomain.New(installdomain.DirectoryUnavailable)
	}
	return os.NewFile(uintptr(fd), path), nil
}

func identity(f *os.File) (installdomain.Identity, error) {
	s, err := f.Stat()
	if err != nil {
		return installdomain.Identity{}, installdomain.New(installdomain.IdentityUnavailable)
	}
	st, ok := s.Sys().(*syscall.Stat_t)
	if !ok {
		return installdomain.Identity{}, installdomain.New(installdomain.IdentityUnavailable)
	}
	return installdomain.Identity{Device: strconv.FormatUint(uint64(st.Dev), 10), Inode: strconv.FormatUint(uint64(st.Ino), 10)}, nil
}
