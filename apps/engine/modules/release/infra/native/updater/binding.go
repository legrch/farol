//go:build darwin || linux

package updater

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

// profileWitness complements profile.Qualify, which pins the ancestor and
// module directories but does not read the desktop's profile marker.
// Keep both descriptors through the last observation under the lifetime claim.
type profileWitness struct {
	mu           sync.Mutex
	binding      profile.Binding
	root, marker *os.File
	stat         unix.Stat_t
	raw          []byte
	computerID   string
	failed       bool
}

// pinProfileBinding measures the binding of the profile that is at root: its
// identity on the disk and the ID in its marker. Nothing of it is anyone's word.
func pinProfileBinding(ctx context.Context, root string) (*profileWitness, error) {
	if ctx == nil || ctx.Err() != nil || !profile.ValidPath(root) || filepath.Base(root) != "go-core" || os.Getuid() != os.Geteuid() {
		return nil, fail(false)
	}
	fd, err := unix.Open(root, profile.OpenFlags, 0)
	if err != nil {
		return nil, fail(false)
	}
	w := &profileWitness{root: os.NewFile(uintptr(fd), root)}
	refuse := func() (*profileWitness, error) { return nil, fail(false, w.Close()) }
	st, err := descriptor.Stat(fd)
	if err != nil {
		return refuse()
	}
	w.binding = profile.Binding{Root: root, Device: uint64(st.Dev), Inode: uint64(st.Ino)}
	if !w.sameRoot() {
		return refuse()
	}
	// Reject a special file before open and again on the borrowed descriptor.
	const name = "profile.json"
	if unix.Fstatat(fd, name, &w.stat, unix.AT_SYMLINK_NOFOLLOW) != nil ||
		!descriptor.Private(w.stat, unix.S_IFREG, 0600, uint32(os.Geteuid())) ||
		w.stat.Size < 1 || w.stat.Size > 4096 {
		return refuse()
	}
	child, err := unix.Openat(fd, name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return refuse()
	}
	w.marker = os.NewFile(uintptr(child), name)
	w.raw = w.read()
	w.binding.ProfileID, w.computerID, err = input.DecodeProfileBinding(w.raw)
	if err != nil || !profile.ValidBinding(w.binding) || w.Check(ctx) != nil {
		return refuse()
	}
	return w, nil
}

func (w *profileWitness) sameRoot() bool {
	var named unix.Stat_t
	st, err := descriptor.Stat(int(w.root.Fd()))
	return err == nil && descriptor.Private(st, unix.S_IFDIR, 0700, uint32(os.Geteuid())) &&
		uint64(st.Dev) == w.binding.Device && uint64(st.Ino) == w.binding.Inode &&
		unix.Lstat(w.binding.Root, &named) == nil && descriptor.Same(st, named) &&
		named.Mode == st.Mode && named.Uid == st.Uid && named.Gid == st.Gid
}

func (w *profileWitness) sameMarker() bool {
	var named unix.Stat_t
	st, err := descriptor.Stat(int(w.marker.Fd()))
	return err == nil && descriptor.Stable(st, w.stat) && st.Gid == w.stat.Gid &&
		unix.Fstatat(int(w.root.Fd()), "profile.json", &named, unix.AT_SYMLINK_NOFOLLOW) == nil &&
		descriptor.Stable(st, named) && st.Gid == named.Gid
}

func (w *profileWitness) read() []byte {
	if !w.sameRoot() || !w.sameMarker() {
		return nil
	}
	var data [4097]byte
	n, err := w.marker.ReadAt(data[:], 0)
	if err != io.EOF || int64(n) != w.stat.Size || !w.sameMarker() || !w.sameRoot() {
		return nil
	}
	return data[:n]
}

func (w *profileWitness) Check(ctx context.Context) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.failed || w.root == nil || w.marker == nil || ctx == nil || ctx.Err() != nil ||
		len(w.raw) == 0 || !bytes.Equal(w.raw, w.read()) || ctx.Err() != nil {
		w.failed = true
		return fail(false)
	}
	return nil
}

func (w *profileWitness) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.root == nil {
		return nil
	}
	var err error
	if w.marker != nil {
		err = w.marker.Close()
		w.marker = nil
	}
	err = join(false, err, w.root.Close())
	w.root = nil
	return err
}
