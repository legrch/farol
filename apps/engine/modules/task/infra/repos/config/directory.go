package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/profile"
)

const directoryFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NONBLOCK | unix.O_CLOEXEC

type binding struct {
	root     string
	identity unix.Stat_t
	err      error
}

// Open records the private profile and any missing home at launch.
func Open(path string) *Repo {
	f := &Repo{
		path:     path,
		exchange: descriptor.Exchange,
		move:     descriptor.MoveNew,
		sync:     (*os.File).Sync,
	}
	home := filepath.Dir(path)
	if filepath.Base(home) == "codex-home" {
		f.profile = bind(filepath.Dir(filepath.Dir(home)))
	}
	dir, err := f.openDirectory()
	if err == nil {
		dir.Close()
	}
	f.absentAtLaunch = errors.Is(err, unix.ENOENT)
	return f
}

func bind(path string) *binding {
	root, err := directory(unix.AT_FDCWD, path)
	if err != nil {
		return &binding{
			root: path,
			err:  err,
		}
	}
	defer unix.Close(root)
	info, err := descriptor.Stat(root)
	return &binding{
		root:     path,
		identity: info,
		err:      err,
	}
}

// Close releases the request pin while retaining the launch identity.
func (f *Repo) Close() {
	if f.dir != nil {
		f.dir.Close()
		f.dir = nil
	}
	f.missing = false
}

func directory(parent int, name string) (int, error) {
	fd, err := unix.Openat(parent, name, directoryFlags|unix.O_NOFOLLOW, 0)
	if err != nil {
		var info unix.Stat_t
		if unix.Fstatat(parent, name, &info, unix.AT_SYMLINK_NOFOLLOW) == nil && info.Mode&unix.S_IFMT == unix.S_IFLNK {
			return -1, domain.ErrConfigLink
		}
	}
	return fd, err
}

func privateHome(root int) (int, error) {
	private, err := directory(root, "farol-private")
	if err != nil {
		return -1, err
	}
	defer unix.Close(private)
	return directory(private, "codex-home")
}

func (b *binding) open() (int, error) {
	root, err := directory(unix.AT_FDCWD, b.root)
	if err != nil {
		if errors.Is(err, unix.ENOENT) && !errors.Is(b.err, unix.ENOENT) {
			return -1, domain.ErrConfigChanged
		}
		return -1, err
	}
	defer unix.Close(root)
	info, err := descriptor.Stat(root)
	if err != nil || b.err != nil || !descriptor.Same(b.identity, info) {
		return -1, domain.ErrConfigChanged
	}
	return privateHome(root)
}

// PhysicalPath uses the opened directory's spelling, including on a
// case-insensitive volume. A dotfiles checkout may live outside the account.
func accountDirectory(path string) bool {
	parts := strings.Split(strings.ToLower(path), "/")
	for i, name := range parts {
		switch name {
		case "farol dev", "farol preview", "io.github.legrch.farol":
			return false
		case "farol-private":
			if i+1 < len(parts) && parts[i+1] == "codex-home" {
				return false
			}
		}
	}
	return true
}

func accountHome(home string) (int, error) {
	// Only the account's .codex may itself be a link.
	fd, err := unix.Open(home, directoryFlags, 0)
	if err != nil {
		return -1, err
	}
	info, statErr := descriptor.Stat(fd)
	physical, pathErr := (profile.Native{}).PhysicalPath(fd)
	if statErr != nil || info.Uid != uint32(os.Geteuid()) || pathErr != nil || !accountDirectory(physical) {
		unix.Close(fd)
		return -1, domain.ErrConfigLink
	}
	return fd, nil
}

func (f *Repo) openDirectory() (*os.File, error) {
	if f.path == "" {
		return nil, os.ErrInvalid
	}
	home := filepath.Dir(f.path)
	var fd int
	var err error
	switch {
	case f.profile != nil:
		fd, err = f.profile.open()
	case filepath.Base(home) == codexclient.HomeName:
		fd, err = accountHome(home)
	default:
		fd, err = directory(unix.AT_FDCWD, home)
	}
	if err != nil {
		return nil, err
	}
	if f.absentAtLaunch {
		unix.Close(fd)
		return nil, domain.ErrConfigChanged
	}
	return os.NewFile(uintptr(fd), home), nil
}

func (f *Repo) pin() error {
	if f.dir != nil || f.missing {
		return f.verify()
	}
	dir, err := f.openDirectory()
	if errors.Is(err, unix.ENOENT) {
		f.missing = true
		return nil
	}
	f.dir = dir
	return err
}

// Resolve for comparison only. All writes still use the original descriptor.
func (f *Repo) verify() error {
	current, err := f.openDirectory()
	if errors.Is(err, unix.ENOENT) && f.missing {
		return nil
	}
	if err != nil {
		return domain.ErrConfigChanged
	}
	defer current.Close()
	if f.dir == nil {
		return domain.ErrConfigChanged
	}
	before, err := descriptor.Stat(int(f.dir.Fd()))
	after, statErr := descriptor.Stat(int(current.Fd()))
	if err != nil || statErr != nil || !descriptor.Same(before, after) {
		return domain.ErrConfigChanged
	}
	return nil
}
