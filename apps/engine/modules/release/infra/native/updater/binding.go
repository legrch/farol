//go:build darwin || linux

package updater

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strconv"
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

func pinProfileBinding(ctx context.Context, b profile.Binding) (*profileWitness, error) {
	if ctx == nil || ctx.Err() != nil || !profile.ValidBinding(b) || filepath.Base(b.Root) != "go-core" || os.Getuid() != os.Geteuid() {
		return nil, fail(false)
	}
	fd, err := unix.Open(b.Root, profile.OpenFlags, 0)
	if err != nil {
		return nil, fail(false)
	}
	w := &profileWitness{binding: b, root: os.NewFile(uintptr(fd), b.Root)}
	refuse := func() (*profileWitness, error) { return nil, fail(false, w.Close()) }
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
	w.computerID, err = input.DecodeProfileBinding(w.raw, b.ProfileID)
	if err != nil || w.Check(ctx) != nil {
		return refuse()
	}
	return w, nil
}

// The supervisor holds the original marker open through child close. Bind
// that observation to this pinned file, including its exact v1/v2 bytes.
// A matching profileId alone cannot detect another Computer in the same root.
func (w *profileWitness) matchesHost(expected string) bool {
	h := sha256.New()
	h.Write([]byte("farol.profile-marker/1\n" + strconv.FormatUint(uint64(w.stat.Dev), 10) + "\n" + strconv.FormatUint(w.stat.Ino, 10) + "\n"))
	h.Write(w.raw)
	return hex.EncodeToString(h.Sum(nil)) == expected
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
