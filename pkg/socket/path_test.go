//go:build darwin || linux

package socket

import (
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestNativeConnectorSocketPrivateRootAndIdentity(t *testing.T) {
	f := newNativeConnector(t, nil)
	other := newNativeConnector(t, nil)
	endpoint := addressOf(f.listener)
	root := filepath.Dir(endpoint.SocketPath)
	if root != f.listener.root || filepath.Dir(root) != socketParent || filepath.Base(endpoint.SocketPath) != "computer.sock" {
		t.Fatal("connector did not select its own private native path")
	}
	// Darwin's sun_path holds 104 bytes and Linux's 108; the smaller limit holds.
	if len(endpoint.SocketPath) >= 104 {
		t.Fatalf("socket path is too long: %d", len(endpoint.SocketPath))
	}
	if root == other.listener.root || endpoint.Token == addressOf(other.listener).Token {
		t.Fatal("independent connector lifetimes reused a path or secret")
	}
	for _, path := range []string{root, endpoint.SocketPath} {
		canonical, err := filepath.EvalSymlinks(path)
		if err != nil || canonical != path {
			t.Fatalf("noncanonical native path: %s", path)
		}
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != uint32(os.Getuid()) {
			t.Fatal("native path is not owned by the current user")
		}
		if path == root {
			if !info.IsDir() || info.Mode().Perm() != 0700 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
				t.Fatal("native root is not a private ordinary 0700 directory")
			}
		} else if info.Mode()&os.ModeSocket == 0 || stat.Nlink != 1 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
			t.Fatal("native endpoint is not a singly linked ordinary socket")
		}
	}
	if !safeRoot(root, f.owned[root]) || !safeSocket(f.owned[endpoint.SocketPath]) || !f.listener.pathsCurrent() {
		t.Fatal("fresh native paths failed qualification")
	}
	if !ownedBy(endpoint.Binding).Valid(endpoint.SocketPath, endpoint.Token) {
		t.Fatal("native endpoint violates its owner's contract")
	}
	nativeConnectorClose(t, f)
	nativeConnectorRetainedInert(t, f, endpoint.SocketPath, root)
}

func TestNativeConnectorSocketChangedPathsNeverDispatch(t *testing.T) {
	for _, change := range []string{"root-mode", "root-identity", "root-symlink", "socket-file", "socket-identity", "socket-symlink"} {
		t.Run(change, func(t *testing.T) {
			f := newNativeConnector(t, nil)
			endpoint := addressOf(f.listener)
			root, dialPath := f.listener.root, endpoint.SocketPath
			switch change {
			case "root-mode":
				if err := os.Chmod(root, 0755); err != nil {
					t.Fatal(err)
				}
			case "root-identity", "root-symlink":
				holder, err := os.MkdirTemp(socketParent, "farol-native-")
				if err != nil {
					t.Fatal(err)
				}
				f.remember(t, holder)
				moved := filepath.Join(holder, "moved")
				if err := os.Rename(root, moved); err != nil {
					t.Fatal(err)
				}
				dialPath = filepath.Join(moved, "computer.sock")
				f.owned[moved], f.owned[dialPath] = f.owned[root], f.owned[endpoint.SocketPath]
				delete(f.owned, root)
				delete(f.owned, endpoint.SocketPath)
				if change == "root-identity" {
					err = os.Mkdir(root, 0700)
				} else {
					err = os.Symlink(moved, root)
				}
				if err != nil {
					f.preserve = true
					t.Fatal(err)
				}
				f.remember(t, root)
			default:
				dialPath = filepath.Join(root, "original.sock")
				if err := os.Rename(endpoint.SocketPath, dialPath); err != nil {
					t.Fatal(err)
				}
				f.owned[dialPath] = f.owned[endpoint.SocketPath]
				delete(f.owned, endpoint.SocketPath)
				var err error
				switch change {
				case "socket-file":
					file, createErr := os.OpenFile(endpoint.SocketPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
					err = createErr
					if err == nil {
						err = file.Close()
					}
				case "socket-identity":
					var replacement *net.UnixListener
					replacement, err = net.ListenUnix("unix", &net.UnixAddr{
						Name: endpoint.SocketPath,
						Net:  "unix",
					})
					if err == nil {
						replacement.SetUnlinkOnClose(false)
						err = replacement.Close()
					}
				case "socket-symlink":
					err = os.Symlink(dialPath, endpoint.SocketPath)
				}
				if err != nil {
					f.preserve = true
					t.Fatal("replacement path creation/handle settlement unknown:", err)
				}
				f.remember(t, endpoint.SocketPath)
			}
			if f.listener.pathsCurrent() {
				t.Fatal("changed native path still qualified")
			}
			// Dial the relocated ORIGINAL listener, not a replacement endpoint.
			// This demonstrates native accept-time refusal, rather than ENOENT or
			// a client-side dial refusal being mistaken for a dispatch gate.
			client := nativeConnectorDial(t, dialPath)
			nativeConnectorRejectedPipeline(t, client, testHello{
				Binding: endpoint.Binding,
				Token:   endpoint.Token,
			}, endpoint.Binding)
			nativeConnectorClose(t, f)
			if f.calls.Load() != 0 {
				t.Fatal("changed native path dispatched queued owner work")
			}
			for path, expected := range f.owned {
				info, err := os.Lstat(path)
				if err != nil || !os.SameFile(expected, info) {
					t.Fatalf("Close removed/replaced original or replacement evidence: %s", path)
				}
			}
		})
	}
}

// The parent check, on real directories of this system: the shared temporary
// directory qualifies; an ordinary root directory and a sticky directory of the
// current user do not.
func TestStickyRootRequiresRootAndStickiness(t *testing.T) {
	own := filepath.Join(t.TempDir(), "sticky")
	if err := os.Mkdir(own, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(own, 0700|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path string
		want bool
	}{{socketParent, true}, {"/usr", false}, {own, os.Getuid() == 0}} {
		info, err := os.Lstat(c.path)
		if err != nil {
			t.Fatal(err)
		}
		if stickyRoot(info) != c.want {
			t.Errorf("%s (%v) = %v", c.path, info.Mode(), !c.want)
		}
	}
	if stickyRoot(nil) || !qualifiedSocketParent() {
		t.Fatal("parent qualification")
	}
}
