//go:build darwin || linux

package boundary

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/filesystem"
)

// The control socket of a Codex server, as every reader of it sees it: the path
// names the socket, or is the link that Codex's daemon leaves to the one it
// keeps in the shared temporary folder.

var (
	// ErrAlias is a link that is not the one Codex makes.
	ErrAlias = errors.New("codex control socket is another link")
	// ErrSocket is a name that does not lead to what it must.
	ErrSocket = errors.New("codex control socket is refused")
)

// ControlSockets finds the control sockets of one account. Temporary is the
// folder in which Codex keeps what its links lead to.
type ControlSockets struct {
	// Owner is the account allowed to control the socket.
	Owner uint32
	// Temporary is the physical parent of the daemon folder.
	Temporary string
	// readlink reads the link before and after target validation.
	readlink func(string) (controlLink, error)
}

// controlLink is a link as it stands: what it says, and which link it is.
type controlLink struct {
	text   string
	owner  uint32
	device uint64
	inode  uint64
}

// readControlLink reads the target and identity of one link.
func readControlLink(path string) (controlLink, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return controlLink{}, err
	}
	native, known := info.Sys().(*syscall.Stat_t)
	if !known {
		return controlLink{}, ErrSocket
	}
	text, err := os.Readlink(path)
	if err != nil {
		return controlLink{}, err
	}
	return controlLink{
		text:   text,
		owner:  native.Uid,
		device: uint64(native.Dev),
		inode:  native.Ino,
	}, nil
}

// ControlSocket is what was verified: the path to connect to, and the identity
// of the socket there. Made is when it was made, which also tells it from a later
// one in the same inode.
type ControlSocket struct {
	// Path is the physical path to dial.
	Path string
	// Device identifies the file system.
	Device uint64
	// Inode identifies the object on that file system.
	Inode uint64
	// Made is the time of creation in nanoseconds.
	Made int64
}

// SocketsOf selects the socket rules for one account.
func SocketsOf(owner uint32) ControlSockets {
	return ControlSockets{
		Owner:     owner,
		Temporary: daemonTemporary,
		readlink:  readControlLink,
	}
}

func (c ControlSocket) identity() string {
	return strconv.FormatUint(c.Device, 10) + ":" + strconv.FormatUint(c.Inode, 10) + ":" + strconv.FormatInt(c.Made, 10)
}

// ServerOf measures the server that listens at the socket's path now. It is zero
// where that path leads to no control socket that Find admits.
func ServerOf(path string) codex.ServerIdentity {
	found, err := Find(SocketsOf(uint32(os.Getuid())), path)
	if err != nil {
		return codex.ServerIdentity{}
	}
	return Server(found)
}

// Server returns the measured identity of the socket.
func Server(c ControlSocket) codex.ServerIdentity {
	return codex.ServerIdentity{
		Device: c.Device,
		Inode:  c.Inode,
		Made:   c.Made,
	}
}

// Silent is positive evidence that no server listens at the path: the socket is
// not there, or it is admitted and refuses a connection. Every other finding,
// and a connection that is neither made nor refused within the bound, says
// nothing.
func Silent(s ControlSockets, ctx context.Context, path string, bound time.Duration) bool {
	found, err := Find(s, path)
	if err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	ctx, cancel := context.WithTimeout(ctx, bound)
	defer cancel()
	connection, err := (&net.Dialer{}).DialContext(ctx, "unix", found.Path)
	if err != nil {
		return errors.Is(err, syscall.ECONNREFUSED)
	}
	_ = connection.Close()
	return false
}

// Find answers the socket of a canonical path. It answers ErrAlias, ErrSocket or
// the error of the file system that kept it from looking.
func Find(s ControlSockets, path string) (ControlSocket, error) {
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
	folder := s.Temporary + "/codex-daemon-" + strconv.FormatUint(uint64(s.Owner), 10)
	target := folder + "/" + digest.Of([]byte(path))
	if link.owner != s.Owner || link.text != target {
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
	if !known || !info.IsDir() || native.Uid != s.Owner || !admits(info.Mode().Perm()) {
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
	if !known || info.Mode()&os.ModeSocket == 0 || native.Uid != s.Owner || info.Mode().Perm()&0o022 != 0 {
		return ControlSocket{}, ErrSocket
	}
	if err := direct(path); err != nil {
		return ControlSocket{}, err
	}
	return ControlSocket{
		Path:   path,
		Device: uint64(native.Dev),
		Inode:  native.Ino,
		Made:   info.ModTime().UnixNano(),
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
