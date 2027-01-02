//go:build darwin || linux

package boundary

import (
	"errors"
	"os"
	"strconv"
	"syscall"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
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

// ControlSockets finds the control sockets of one account.
type ControlSockets struct {
	// owner is the account allowed to control the socket.
	owner uint32
	// temporary is the physical parent of the daemon folder, where Codex keeps
	// what its links lead to.
	temporary string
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
// of the socket there. The time it was made also tells it from a later
// one in the same inode.
type ControlSocket struct {
	// Path is the physical path to dial.
	Path string
	// device identifies the file system.
	device uint64
	// inode identifies the object on that file system.
	inode uint64
	// made is the time of creation in nanoseconds.
	made int64
}

// SocketsOf selects the socket rules for one account.
func SocketsOf(owner uint32) ControlSockets {
	return ControlSockets{
		owner:     owner,
		temporary: daemonTemporary,
		readlink:  readControlLink,
	}
}

func (c ControlSocket) identity() string {
	return strconv.FormatUint(c.device, 10) + ":" + strconv.FormatUint(c.inode, 10) + ":" + strconv.FormatInt(c.made, 10)
}

// ServerOf measures the server that listens at the socket's path now. It is zero
// where that path leads to no control socket that Find admits.
func ServerOf(path string) codex.ServerIdentity {
	found, err := SocketsOf(uint32(os.Getuid())).Find(path)
	if err != nil {
		return codex.ServerIdentity{}
	}
	return Server(found)
}

// Server returns the measured identity of the socket.
func Server(c ControlSocket) codex.ServerIdentity {
	return codex.ServerIdentity{
		Device: c.device,
		Inode:  c.inode,
		Made:   c.made,
	}
}
