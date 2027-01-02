//go:build darwin || linux

package boundary

import (
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"syscall"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/filesystem"
)

// Find answers the socket of a canonical path. It answers ErrAlias, ErrSocket or
// the error of the file system that kept it from looking.
func (s ControlSockets) Find(path string) (ControlSocket, error) {
	if !filesystemclient.Canonical(path) {
		return ControlSocket{}, ErrSocket
	}
	info, err := os.Lstat(path)
	if err != nil {
		return ControlSocket{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return s.linked(path)
	}
	return s.at(path)
}

// linked follows the one link Codex makes: the account's own, to the digest of
// the path, in the account's own daemon folder. The link is read again after what
// it leads to was verified, and has to be the same one.
func (s ControlSockets) linked(path string) (ControlSocket, error) {
	link, err := s.readlink(path)
	if err != nil {
		return ControlSocket{}, err
	}
	folder := s.temporary + "/codex-daemon-" + strconv.FormatUint(uint64(s.owner), 10)
	target := folder + "/" + digest.Of([]byte(path))
	if link.owner != s.owner || link.text != target {
		return ControlSocket{}, ErrAlias
	}
	if err := s.folder(filepath.Dir(path), func(mode fs.FileMode) bool { return mode&0o022 == 0 }); err != nil {
		return ControlSocket{}, err
	}
	if err := s.folder(folder, func(mode fs.FileMode) bool { return mode == 0o700 }); err != nil {
		return ControlSocket{}, err
	}
	found, err := s.at(target)
	if err != nil {
		return ControlSocket{}, err
	}
	again, err := s.readlink(path)
	if err != nil {
		return ControlSocket{}, err
	}
	if again != link {
		return ControlSocket{}, ErrAlias
	}
	return found, nil
}

// folder admits a real folder of the account, reached through no link, whose
// permissions are admitted.
func (s ControlSockets) folder(path string, admits func(fs.FileMode) bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	native, known := info.Sys().(*syscall.Stat_t)
	if !known || !info.IsDir() || native.Uid != s.owner || !admits(info.Mode().Perm()) {
		return ErrSocket
	}
	return direct(path)
}

// at admits a socket of the account, by its canonical name, that no other account
// may write to.
func (s ControlSockets) at(path string) (ControlSocket, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return ControlSocket{}, err
	}
	native, known := info.Sys().(*syscall.Stat_t)
	if !known || info.Mode()&os.ModeSocket == 0 || native.Uid != s.owner || info.Mode().Perm()&0o022 != 0 {
		return ControlSocket{}, ErrSocket
	}
	if err := direct(path); err != nil {
		return ControlSocket{}, err
	}
	return ControlSocket{
		Path:   path,
		device: uint64(native.Dev),
		inode:  native.Ino,
		made:   info.ModTime().UnixNano(),
	}, nil
}

// direct holds where no link is on the way to the name.
func direct(path string) error {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if real != path {
		return ErrSocket
	}
	return nil
}
