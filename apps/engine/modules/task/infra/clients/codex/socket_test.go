//go:build darwin || linux

package codex

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// codexLink is the shape Codex's daemon leaves: at the socket's path a link into
// its folder of the shared temporary one, and the socket there.
type codexLink struct {
	link      string
	temporary string
	folder    string
	target    string
}

// shortFolder stands for the shared temporary folder. A socket path below it has
// the daemon folder and a digest to hold, so its own name must be very short.
func shortFolder(t *testing.T) string {
	t.Helper()
	for {
		folder := fmt.Sprintf("%s/f%05x", temporaryRoot, rand.IntN(1<<20))
		err := os.Mkdir(folder, 0o700)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(folder) })
		return folder
	}
}

// linked moves the socket that listens at path to where Codex would keep it.
func linked(t *testing.T, path string) codexLink {
	t.Helper()
	l := codexLink{
		link:      path,
		temporary: shortFolder(t),
	}
	l.folder = l.temporary + "/codex-daemon-" + strconv.Itoa(os.Getuid())
	sum := sha256.Sum256([]byte(path))
	l.target = l.folder + "/" + hex.EncodeToString(sum[:])
	if err := errors.Join(os.Mkdir(l.folder, 0o700), os.Rename(path, l.target), os.Symlink(l.target, path)); err != nil {
		t.Fatal(err)
	}
	return l
}

func listenAt(t *testing.T, path string) {
	t.Helper()
	listener, err := net.ListenUnix("unix", &net.UnixAddr{
		Name: path,
		Net:  "unix",
	})
	if err != nil {
		t.Fatal(err)
	}
	listener.SetUnlinkOnClose(false)
	t.Cleanup(func() { _ = listener.Close() })
	if err := os.Chmod(path, 0o700); err != nil {
		t.Fatal(err)
	}
}

func relink(t *testing.T, path, target string) {
	t.Helper()
	if err := errors.Join(os.Remove(path), os.Symlink(target, path)); err != nil {
		t.Fatal(err)
	}
}

// codexLinkCases are what every reader of the socket is shown: want is nil where
// the socket is admitted.
var codexLinkCases = map[string]struct {
	change func(*testing.T, codexLink, *controlSockets)
	want   error
}{
	"Codex's link": {change: func(*testing.T, codexLink, *controlSockets) {}},
	"another digest": {func(t *testing.T, l codexLink, _ *controlSockets) {
		other := l.folder + "/" + strings.Repeat("0", 64)
		listenAt(t, other)
		relink(t, l.link, other)
	}, errAlias},
	"the folder of another user": {func(t *testing.T, l codexLink, _ *controlSockets) {
		folder := l.temporary + "/codex-daemon-" + strconv.Itoa(os.Getuid()+1)
		target := filepath.Join(folder, filepath.Base(l.target))
		if err := errors.Join(os.Mkdir(folder, 0o700), os.Rename(l.target, target)); err != nil {
			t.Fatal(err)
		}
		relink(t, l.link, target)
	}, errAlias},
	"a folder others may enter": {func(t *testing.T, l codexLink, _ *controlSockets) {
		if err := os.Chmod(l.folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}, errSocket},
	"a folder that is a link": {func(t *testing.T, l codexLink, _ *controlSockets) {
		moved := l.temporary + "/m"
		if err := errors.Join(os.Rename(l.folder, moved), os.Symlink(moved, l.folder)); err != nil {
			t.Fatal(err)
		}
	}, errSocket},
	"a parent others may write": {func(t *testing.T, l codexLink, _ *controlSockets) {
		if err := os.Chmod(filepath.Dir(l.link), 0o722); err != nil {
			t.Fatal(err)
		}
	}, errSocket},
	"a file for a target": {func(t *testing.T, l codexLink, _ *controlSockets) {
		if err := errors.Join(os.Remove(l.target), os.WriteFile(l.target, nil, 0o600)); err != nil {
			t.Fatal(err)
		}
	}, errSocket},
	"a link for a target": {func(t *testing.T, l codexLink, _ *controlSockets) {
		other := l.temporary + "/s"
		if err := os.Rename(l.target, other); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(other, l.target); err != nil {
			t.Fatal(err)
		}
	}, errSocket},
	"a target others may write": {func(t *testing.T, l codexLink, _ *controlSockets) {
		if err := os.Chmod(l.target, 0o722); err != nil {
			t.Fatal(err)
		}
	}, errSocket},
	"a link into another place": {func(t *testing.T, l codexLink, _ *controlSockets) {
		other := l.temporary + "/s"
		listenAt(t, other)
		relink(t, l.link, other)
	}, errAlias},
	"a relative link": {func(t *testing.T, l codexLink, _ *controlSockets) {
		relative, err := filepath.Rel(filepath.Dir(l.link), l.target)
		if err != nil {
			t.Fatal(err)
		}
		relink(t, l.link, relative)
	}, errAlias},
	"a dangling link": {func(t *testing.T, l codexLink, _ *controlSockets) {
		if err := os.Remove(l.target); err != nil {
			t.Fatal(err)
		}
	}, fs.ErrNotExist},
	"repointed between the two reads": {func(t *testing.T, l codexLink, s *controlSockets) {
		reads := 0
		s.readlink = func(path string) (controlLink, error) {
			if reads++; reads == 2 {
				relink(t, path, l.temporary+"/s")
			}
			return readControlLink(path)
		}
	}, errAlias},
	"a link of another account": {func(_ *testing.T, _ codexLink, s *controlSockets) {
		s.readlink = func(path string) (controlLink, error) {
			link, err := readControlLink(path)
			link.owner++
			return link, err
		}
	}, errAlias},
	"a new link with the same text between the two reads": {func(t *testing.T, l codexLink, s *controlSockets) {
		reads := 0
		s.readlink = func(path string) (controlLink, error) {
			// Every look reads the link twice. The former link stands while the next is
			// made, so it has another inode.
			if reads++; reads%2 == 0 {
				if err := errors.Join(os.Symlink(l.target, path+".n"), os.Rename(path+".n", path)); err != nil {
					t.Fatal(err)
				}
			}
			return readControlLink(path)
		}
	}, errAlias},
}

func socketNode(t *testing.T, path string) controlSocket {
	t.Helper()
	var native syscall.Stat_t
	if err := syscall.Lstat(path, &native); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return controlSocket{
		path:   path,
		device: uint64(native.Dev),
		inode:  native.Ino,
		made:   info.ModTime().UnixNano(),
	}
}

// standSocket is a socket at a short path of its own.
func standSocket(t *testing.T) string {
	t.Helper()
	path := shortFolder(t) + "/c"
	listenAt(t, path)
	return path
}

func TestControlSocketIsTheSocketItself(t *testing.T) {
	path := standSocket(t)
	found, err := socketsOf(uint32(os.Getuid())).find(path)
	if err != nil || found != socketNode(t, path) {
		t.Fatal(found, err)
	}
	if _, err := socketsOf(uint32(os.Getuid()) + 1).find(path); !errors.Is(err, errSocket) {
		t.Error("another owner: ", err)
	}
}

func TestControlSocketFollowsOnlyCodexsLink(t *testing.T) {
	for name, tc := range codexLinkCases {
		t.Run(name, func(t *testing.T) {
			l := linked(t, standSocket(t))
			sockets := socketsOf(uint32(os.Getuid()))
			sockets.temporary = l.temporary
			tc.change(t, l, &sockets)
			found, err := sockets.find(l.link)
			if !errors.Is(err, tc.want) {
				t.Fatal(found, err)
			}
			if tc.want == nil && found != socketNode(t, l.target) {
				t.Error(found)
			}
			if tc.want != nil && found != (controlSocket{}) {
				t.Error(found)
			}
		})
	}
}

func TestAttachReachesTheSocketBehindCodexsLink(t *testing.T) {
	codes := map[error]string{
		errAlias:       codex.SocketAlias,
		errSocket:      codex.SocketInvalid,
		fs.ErrNotExist: codex.SocketNotFound,
	}
	for name, tc := range codexLinkCases {
		t.Run(name, func(t *testing.T) {
			r := run(t, "")
			l := linked(t, r.host.Socket)
			r.connections.sockets.temporary = l.temporary
			tc.change(t, l, &r.connections.sockets)
			if tc.want != nil {
				if _, err := r.connections.Attach(context.Background(), r.host); refusal(err).Code != codes[tc.want] {
					t.Error(err)
				}
				if _, err := os.Lstat(r.host.Executable + ".started"); err == nil {
					t.Error("a proxy was started")
				}
				return
			}
			attached := r.attach()
			if given, err := os.ReadFile(r.host.Executable + ".socket"); err != nil || string(given) != l.target+"\n" {
				t.Errorf("the proxy was given %q, %v", given, err)
			}
			if err := attached.Same(context.Background()); err != nil {
				t.Error("the same server: ", err)
			}
			listenAt(t, l.temporary+"/n")
			if err := os.Rename(l.temporary+"/n", l.target); err != nil {
				t.Fatal(err)
			}
			if err := attached.Same(context.Background()); refusal(err).Code != codex.SocketInvalid {
				t.Error("another server: ", err)
			}
		})
	}
}

func TestNativeBoundaryAdmitsOnlyCodexsLink(t *testing.T) {
	for name, tc := range codexLinkCases {
		t.Run(name, func(t *testing.T) {
			s, _ := pinnedScratchSelection(t)
			boundary := NativeBoundary().(*nativeBoundary)
			l := linked(t, s.SocketPath)
			boundary.sockets.temporary = l.temporary
			tc.change(t, l, &boundary.sockets)
			err := boundary.Verify(context.Background(), s)
			if tc.want != nil {
				if !errors.Is(err, domain.ErrIdentity) {
					t.Error(err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			listenAt(t, l.temporary+"/n")
			if err := os.Rename(l.temporary+"/n", l.target); err != nil {
				t.Fatal(err)
			}
			if err := boundary.Verify(context.Background(), s); !errors.Is(err, domain.ErrIdentity) {
				t.Error("a replaced target was accepted", err)
			}
		})
	}
}

func TestNativeBoundaryLaunchesTheProxyAtTheVerifiedSocket(t *testing.T) {
	s, _ := pinnedScratchSelection(t)
	image := []byte("#!/bin/sh\n" + `echo "$4" > "$HOME/socket"` + "\n")
	syscall.ForkLock.RLock()
	err := os.WriteFile(s.ExecutablePath, image, 0o700)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(image)
	s.ExecutableSHA256 = hex.EncodeToString(sum[:])
	boundary := NativeBoundary().(*nativeBoundary)
	l := linked(t, s.SocketPath)
	boundary.sockets.temporary = l.temporary
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	process, err := boundary.Launch(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	defer process.Close()
	if err := process.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	if given, err := os.ReadFile(filepath.Join(s.ScratchRoot, "socket")); err != nil || string(given) != l.target+"\n" {
		t.Errorf("the proxy was given %q, %v", given, err)
	}
}

func TestEnsureProvesTheSocketBehindCodexsLink(t *testing.T) {
	for name, tc := range codexLinkCases {
		t.Run(name, func(t *testing.T) {
			f := standDaemon(t)
			l := linked(t, codex.ControlSocket(f.home))
			f.daemon.sockets.temporary = l.temporary
			tc.change(t, l, &f.daemon.sockets)
			if tc.want != nil {
				f.refused(codex.DaemonIdentityMismatch)
				return
			}
			server, err := f.ensure()
			want := socketNode(t, l.target)
			if err != nil || server.Socket != l.link || server.Device != want.device || server.Inode != want.inode || server.Made != want.made {
				t.Error(server, err)
			}
		})
	}
}

func TestServerOfNamesTheListeningSocket(t *testing.T) {
	path := standSocket(t)
	node := socketNode(t, path)
	first := ServerOf(path)
	if first != (codex.ServerIdentity{
		Device: node.device,
		Inode:  node.inode,
		Made:   node.made,
	}) || node.made == 0 {
		t.Fatal(first)
	}
	// The same inode with a socket that was made at another time is another server.
	later := time.Unix(0, node.made).Add(time.Second)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	if got := ServerOf(path); got == first || got.Device != first.Device || got.Inode != first.Inode || got.Made != later.UnixNano() {
		t.Error("made at another time: ", got, first)
	}
	if found := socketNode(t, path); found.identity() == node.identity() {
		t.Error("the boundary takes it for the same: ", found.identity())
	}
	// The old one keeps its inode, so the next cannot be given it again.
	if err := os.Rename(path, path+".o"); err != nil {
		t.Fatal(err)
	}
	if got := ServerOf(path); got != (codex.ServerIdentity{}) {
		t.Error("a server without a socket: ", got)
	}
	listenAt(t, path)
	if got := ServerOf(path); got == (codex.ServerIdentity{}) || got == first {
		t.Error("the replaced server: ", got)
	}
	file := filepath.Join(filepath.Dir(path), "f")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ServerOf(file); got != (codex.ServerIdentity{}) {
		t.Error("a file is no server: ", got)
	}
}
