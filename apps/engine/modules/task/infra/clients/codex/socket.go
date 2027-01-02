//go:build darwin || linux

package codex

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
	// errAlias is a link that is not the one Codex makes.
	errAlias = errors.New("codex control socket is another link")
	// errSocket is a name that does not lead to what it must.
	errSocket = errors.New("codex control socket is refused")
)

// controlSockets finds the control sockets of one account. temporary is the
// folder in which Codex keeps what its links lead to.
type controlSockets struct {
	owner     uint32
	temporary string
	readlink  func(string) (controlLink, error)
}

// controlLink is a link as it stands: what it says, and which link it is.
type controlLink struct {
	text   string
	owner  uint32
	device uint64
	inode  uint64
}

func readControlLink(path string) (controlLink, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return controlLink{}, err
	}
	native, known := info.Sys().(*syscall.Stat_t)
	if !known {
		return controlLink{}, errSocket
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

// controlSocket is what was verified: the path to connect to, and the identity
// of the socket there. made is when it was made, which also tells it from a later
// one in the same inode.
type controlSocket struct {
	path   string
	device uint64
	inode  uint64
	made   int64
}

func socketsOf(owner uint32) controlSockets {
	return controlSockets{
		owner:     owner,
		temporary: daemonTemporary,
		readlink:  readControlLink,
	}
}

func (c controlSocket) identity() string {
	return strconv.FormatUint(c.device, 10) + ":" + strconv.FormatUint(c.inode, 10) + ":" + strconv.FormatInt(c.made, 10)
}

// ServerOf measures the server that listens at the socket's path now. It is zero
// where that path leads to no control socket that find admits.
func ServerOf(path string) codex.ServerIdentity {
	found, err := socketsOf(uint32(os.Getuid())).find(path)
	if err != nil {
		return codex.ServerIdentity{}
	}
	return found.server()
}

func (c controlSocket) server() codex.ServerIdentity {
	return codex.ServerIdentity{
		Device: c.device,
		Inode:  c.inode,
		Made:   c.made,
	}
}

// silent is positive evidence that no server listens at the path: the socket is
// not there, or it is admitted and refuses a connection. Every other finding,
// and a connection that is neither made nor refused within the bound, says
// nothing.
func (s controlSockets) silent(ctx context.Context, path string, bound time.Duration) bool {
	found, err := s.find(path)
	if err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	ctx, cancel := context.WithTimeout(ctx, bound)
	defer cancel()
	connection, err := (&net.Dialer{}).DialContext(ctx, "unix", found.path)
	if err != nil {
		return errors.Is(err, syscall.ECONNREFUSED)
	}
	_ = connection.Close()
	return false
}

// find answers the socket of a canonical path. It answers errAlias, errSocket or
// the error of the file system that kept it from looking.
func (s controlSockets) find(path string) (controlSocket, error) {
	if !filesystemclient.Canonical(path) {
		return controlSocket{}, errSocket
	}
	info, err := os.Lstat(path)
	if err != nil {
		return controlSocket{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return s.linked(path)
	}
	return s.at(path)
}

// linked follows the one link Codex makes: the account's own, to the digest of
// the path, in the account's own daemon folder. The link is read again after what
// it leads to was verified, and has to be the same one.
func (s controlSockets) linked(path string) (controlSocket, error) {
	link, err := s.readlink(path)
	if err != nil {
		return controlSocket{}, err
	}
	folder := s.temporary + "/codex-daemon-" + strconv.FormatUint(uint64(s.owner), 10)
	target := folder + "/" + digest.Of([]byte(path))
	if link.owner != s.owner || link.text != target {
		return controlSocket{}, errAlias
	}
	if err := s.folder(filepath.Dir(path), func(mode fs.FileMode) bool { return mode&0o022 == 0 }); err != nil {
		return controlSocket{}, err
	}
	if err := s.folder(folder, func(mode fs.FileMode) bool { return mode == 0o700 }); err != nil {
		return controlSocket{}, err
	}
	found, err := s.at(target)
	if err != nil {
		return controlSocket{}, err
	}
	again, err := s.readlink(path)
	if err != nil {
		return controlSocket{}, err
	}
	if again != link {
		return controlSocket{}, errAlias
	}
	return found, nil
}

// folder admits a real folder of the account, reached through no link, whose
// permissions are admitted.
func (s controlSockets) folder(path string, admits func(fs.FileMode) bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	native, known := info.Sys().(*syscall.Stat_t)
	if !known || !info.IsDir() || native.Uid != s.owner || !admits(info.Mode().Perm()) {
		return errSocket
	}
	return direct(path)
}

// at admits a socket of the account, by its canonical name, that no other account
// may write to.
func (s controlSockets) at(path string) (controlSocket, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return controlSocket{}, err
	}
	native, known := info.Sys().(*syscall.Stat_t)
	if !known || info.Mode()&os.ModeSocket == 0 || native.Uid != s.owner || info.Mode().Perm()&0o022 != 0 {
		return controlSocket{}, errSocket
	}
	if err := direct(path); err != nil {
		return controlSocket{}, err
	}
	return controlSocket{
		path:   path,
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
		return errSocket
	}
	return nil
}
