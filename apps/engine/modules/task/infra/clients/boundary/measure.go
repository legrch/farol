//go:build darwin || linux

package boundary

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"strconv"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/filesystem"
	gitclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/git"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

type nativeBoundary struct {
	mu         sync.Mutex
	identities map[string]string
	read       *Reading
	sockets    ControlSockets
}

// measurement is the executable as it was last read in full.
type measurement struct {
	path   string
	digest string
	stamp  filesystemclient.Stamp
}

// Reading holds the latest measurement and counts the full reads. The boundaries
// that one composition made share it, and nothing else passes between them.
type Reading struct {
	mu    sync.Mutex
	last  measurement
	count int
}

func (r *Reading) holds(m measurement) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last == m
}

// begin forgets the last measurement: a read that is refused leaves none.
func (r *Reading) begin() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.last, r.count = measurement{}, r.count+1
}

func (r *Reading) keep(m measurement) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.last = m
}

func (r *Reading) reads() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.count
}

// Settled is how long a file must have been left alone before its stamp can
// stand for its bytes: a file clock is coarse, so a write that follows another
// closely can keep the same times.
const Settled = 2 * time.Second

func (b *nativeBoundary) Verify(ctx context.Context, s selectionclient.Selection) error {
	_, err := b.verify(ctx, s, false)
	return err
}

// VerifyJournal checks the workspace without consulting or changing the
// transport identities pinned by Verify.
func (b *nativeBoundary) VerifyJournal(ctx context.Context, s selectionclient.Selection) error {
	if ctx.Err() != nil || !selectionclient.Valid(s) || s.StopOnly {
		return domain.ErrUnavailable
	}
	return folders(ctx, s.Binding)
}

// folders checks the physical project and writer and the Git identity they share.
func folders(ctx context.Context, b task.Binding) error {
	for _, root := range []task.Root{b.Project, b.Writer} {
		st, n, err := filesystemclient.Metadata(root.Path)
		if err != nil || !st.IsDir() || strconv.FormatUint(uint64(n.Dev), 10) != root.Device || strconv.FormatUint(n.Ino, 10) != root.Inode {
			return domain.ErrIdentity
		}
		common, err := gitclient.Common(ctx, root)
		if err != nil || common != root.GitCommonDirectory {
			return domain.ErrIdentity
		}
	}
	st, _, err := filesystemclient.Metadata(b.Project.GitCommonDirectory)
	if err != nil || !st.IsDir() {
		return domain.ErrIdentity
	}
	return nil
}

// verify checks the whole selection, and of one that only stops all but the
// folders. running says that the executable's bytes are about to run. It answers
// the path of the socket it verified.
func (b *nativeBoundary) verify(ctx context.Context, s selectionclient.Selection, running bool) (string, error) {
	if ctx.Err() != nil || !selectionclient.Valid(s) {
		return "", domain.ErrUnavailable
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	// A turn is stopped wherever its folder went and whatever branch it is on:
	// nothing that only stops works in the folder.
	if !s.StopOnly {
		if err := folders(ctx, s.Binding); err != nil {
			return "", err
		}
	}
	identities := map[string]string{}
	scratch, err := scratchIdentity(s)
	if err != nil {
		return "", err
	}
	identities["scratch"] = scratch
	socket, err := Find(b.sockets, s.SocketPath)
	if err != nil || s.Server != (codex.ServerIdentity{}) && Server(socket) != s.Server {
		return "", domain.ErrIdentity
	}
	identities["socket"] = socket.identity()
	st, n, err := filesystemclient.Metadata(s.ExecutablePath)
	if err != nil || !st.Mode().IsRegular() || n.Nlink != 1 || st.Mode().Perm()&0111 == 0 || st.Mode().Perm()&0022 != 0 || n.Uid != uint32(os.Getuid()) && n.Uid != 0 || st.Size() <= 0 {
		return "", domain.ErrIdentity
	}
	identities["executable"] = identity(n)
	// A changed executable can act only by being started, so its bytes are read
	// in full when they are about to run. Any other verification asks whether
	// the name still leads to the unchanged file that was read, and reads it
	// again when that cannot be shown.
	if running || !b.covers(s) {
		if err := Measure(b.read, ctx, s, st); err != nil {
			return "", err
		}
	}
	// Hashing takes a while; the directory the client starts in is checked again.
	if again, err := scratchIdentity(s); err != nil || again != identities["scratch"] {
		return "", domain.ErrIdentity
	}
	for key, id := range identities {
		if existing, ok := b.identities[key]; ok && existing != id {
			return "", domain.ErrIdentity
		}
	}
	if ctx.Err() != nil {
		return "", domain.ErrUnavailable
	}
	b.identities = identities
	return socket.Path, nil
}

// covers holds while the selected name leads to the very file that was read,
// with the same size, mode, owner, links, modification and change time. A write,
// a rename, a change of mode or new times set with utimes move the change time,
// which a user cannot set back. A store through a writable shared mapping may
// move no time until the mapping goes away: it stays unseen until then, or until
// the next start reads the file in full.
func (b *nativeBoundary) covers(s selectionclient.Selection) bool {
	var named unix.Stat_t
	return unix.Lstat(s.ExecutablePath, &named) == nil &&
		b.read.holds(measurement{s.ExecutablePath, s.ExecutableSHA256, filesystemclient.Identity(named)})
}

// Measure reads the executable that st describes through one descriptor. What it
// read is kept only if the file had settled and did not change during the read.
func Measure(read *Reading, ctx context.Context, s selectionclient.Selection, st os.FileInfo) error {
	read.begin()
	f, err := os.Open(s.ExecutablePath)
	if err != nil {
		return domain.ErrIdentity
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(st, opened) {
		return domain.ErrIdentity
	}
	began := time.Now()
	var before, after unix.Stat_t
	if unix.Fstat(int(f.Fd()), &before) != nil {
		return domain.ErrIdentity
	}
	h := sha256.New()
	buffer := make([]byte, 32*1024)
	var written int64
	for {
		if ctx.Err() != nil {
			return domain.ErrUnavailable
		}
		n, err := f.Read(buffer)
		written += int64(n)
		if written > st.Size() {
			return domain.ErrIdentity
		}
		_, _ = h.Write(buffer[:n])
		if err == io.EOF {
			break
		}
		if err != nil || n == 0 {
			return domain.ErrIdentity
		}
	}
	if written != st.Size() || hex.EncodeToString(h.Sum(nil)) != s.ExecutableSHA256 {
		return domain.ErrIdentity
	}
	named, _, err := filesystemclient.Metadata(s.ExecutablePath)
	if err != nil || !os.SameFile(st, named) || named.Size() != st.Size() || named.ModTime() != st.ModTime() || named.Mode() != st.Mode() {
		return domain.ErrIdentity
	}
	stamp := filesystemclient.Identity(before)
	if unix.Fstat(int(f.Fd()), &after) != nil || filesystemclient.Identity(after) != stamp {
		return domain.ErrIdentity
	}
	if began.Sub(time.Unix(stamp.Changed.Unix())) > Settled {
		read.keep(measurement{s.ExecutablePath, s.ExecutableSHA256, stamp})
	}
	return nil
}

// scratchIdentity compares the qualified identity every time, so a directory
// swapped in before the first verification never becomes the boundary's baseline.
func scratchIdentity(s selectionclient.Selection) (string, error) {
	st, n, err := filesystemclient.Metadata(s.ScratchRoot)
	if err != nil || !st.IsDir() || st.Mode().Perm() != 0700 || n.Uid != uint32(os.Getuid()) ||
		(s.ScratchDevice != 0 || s.ScratchInode != 0) && (uint64(n.Dev) != s.ScratchDevice || n.Ino != s.ScratchInode) {
		return "", domain.ErrIdentity
	}
	return identity(n), nil
}

// identity joins the physical device and inode of a measured object.
func identity(n *syscall.Stat_t) string {
	return strconv.FormatUint(uint64(n.Dev), 10) + ":" + strconv.FormatUint(n.Ino, 10)
}
