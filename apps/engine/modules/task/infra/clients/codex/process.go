//go:build darwin || linux

package codex

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	domain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type nativeBoundary struct {
	mu         sync.Mutex
	identities map[string]string
	read       *reading
	sockets    controlSockets
}

// measurement is the executable as it was last read in full.
type measurement struct {
	path, digest string
	stamp        gitMetadataStamp
}

// reading holds the latest measurement and counts the full reads. The boundaries
// that one composition made share it, and nothing else passes between them.
type reading struct {
	mu    sync.Mutex
	last  measurement
	count int
}

func (r *reading) holds(m measurement) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last == m
}

// begin forgets the last measurement: a read that is refused leaves none.
func (r *reading) begin() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.last, r.count = measurement{}, r.count+1
}

func (r *reading) keep(m measurement) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.last = m
}

func (r *reading) reads() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.count
}

// settled is how long a file must have been left alone before its stamp can
// stand for its bytes: a file clock is coarse, so a write that follows another
// closely can keep the same times.
const settled = 2 * time.Second

// NativeBoundary implements the actual filesystem/Git/proxy boundary on
// Darwin, and on Linux, which is a test target. Lstat, symlink resolution,
// device/inode identity, mode, owner, link count, one SIGTERM to the owned
// child and its observed Wait mean the same on both; only childPath differs.
// Construction is inert. Verify/Launch are opt-in host operations; hermetic
// tests never call them. It has no installed-profile/auth/discovery reads.
func NativeBoundary() Boundary {
	boundary, _ := nativeBoundaries()
	return boundary()
}

// nativeBoundaries makes boundaries that share what they have read of an
// executable, and counts the full reads among them. Each still holds its own
// account of the socket, scratch and executable it has seen.
func nativeBoundaries() (func() Boundary, func() int) {
	shared := &reading{}
	sockets := socketsOf(uint32(os.Getuid()))
	return func() Boundary {
		return &nativeBoundary{identities: map[string]string{}, read: shared, sockets: sockets}
	}, shared.reads
}

func metadata(p string) (os.FileInfo, *syscall.Stat_t, error) {
	if !canonical(p) {
		return nil, nil, task.ErrIdentity
	}
	st, err := os.Lstat(p)
	if err != nil || st.Mode()&os.ModeSymlink != 0 {
		return nil, nil, task.ErrIdentity
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil || real != p {
		return nil, nil, task.ErrIdentity
	}
	native, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, nil, task.ErrIdentity
	}
	return st, native, nil
}
func (b *nativeBoundary) Verify(ctx context.Context, s Selection) error {
	_, err := b.verify(ctx, s, false)
	return err
}

// VerifyJournal checks the workspace without consulting or changing the
// transport identities pinned by Verify.
func (b *nativeBoundary) VerifyJournal(ctx context.Context, s Selection) error {
	if ctx.Err() != nil || !s.valid() || s.StopOnly {
		return task.ErrUnavailable
	}
	return folders(ctx, s.Binding)
}

// folders checks the physical project and writer and the Git identity they share.
func folders(ctx context.Context, b task.Binding) error {
	for _, root := range []task.Root{b.Project, b.Writer} {
		st, n, err := metadata(root.Path)
		if err != nil || !st.IsDir() || strconv.FormatUint(uint64(n.Dev), 10) != root.Device || strconv.FormatUint(n.Ino, 10) != root.Inode {
			return task.ErrIdentity
		}
		common, err := gitCommon(ctx, root)
		if err != nil || common != root.GitCommonDirectory {
			return task.ErrIdentity
		}
	}
	st, _, err := metadata(b.Project.GitCommonDirectory)
	if err != nil || !st.IsDir() {
		return task.ErrIdentity
	}
	return nil
}

// verify checks the whole selection, and of one that only stops all but the
// folders. running says that the executable's bytes are about to run. It answers
// the path of the socket it verified.
func (b *nativeBoundary) verify(ctx context.Context, s Selection, running bool) (string, error) {
	if ctx.Err() != nil || !s.valid() {
		return "", task.ErrUnavailable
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
	socket, err := b.sockets.find(s.SocketPath)
	if err != nil || s.Server != (domain.ServerIdentity{}) && socket.server() != s.Server {
		return "", task.ErrIdentity
	}
	identities["socket"] = socket.identity()
	st, n, err := metadata(s.ExecutablePath)
	if err != nil || !st.Mode().IsRegular() || n.Nlink != 1 || st.Mode().Perm()&0111 == 0 || st.Mode().Perm()&0022 != 0 || n.Uid != uint32(os.Getuid()) && n.Uid != 0 || st.Size() <= 0 {
		return "", task.ErrIdentity
	}
	identities["executable"] = identity(n)
	// A changed executable can act only by being started, so its bytes are read
	// in full when they are about to run. Any other verification asks whether
	// the name still leads to the unchanged file that was read, and reads it
	// again when that cannot be shown.
	if running || !b.covers(s) {
		if err := b.measure(ctx, s, st); err != nil {
			return "", err
		}
	}
	// Hashing takes a while; the directory the client starts in is checked again.
	if again, err := scratchIdentity(s); err != nil || again != identities["scratch"] {
		return "", task.ErrIdentity
	}
	for key, id := range identities {
		if existing, ok := b.identities[key]; ok && existing != id {
			return "", task.ErrIdentity
		}
	}
	if ctx.Err() != nil {
		return "", task.ErrUnavailable
	}
	b.identities = identities
	return socket.path, nil
}

// covers holds while the selected name leads to the very file that was read,
// with the same size, mode, owner, links, modification and change time. A write,
// a rename, a change of mode or new times set with utimes move the change time,
// which a user cannot set back. A store through a writable shared mapping may
// move no time until the mapping goes away: it stays unseen until then, or until
// the next start reads the file in full.
func (b *nativeBoundary) covers(s Selection) bool {
	var named unix.Stat_t
	return unix.Lstat(s.ExecutablePath, &named) == nil &&
		b.read.holds(measurement{s.ExecutablePath, s.ExecutableSHA256, gitMetadataIdentity(named)})
}

// measure reads the executable that st describes through one descriptor. What it
// read is kept only if the file had settled and did not change during the read.
func (b *nativeBoundary) measure(ctx context.Context, s Selection, st os.FileInfo) error {
	b.read.begin()
	f, err := os.Open(s.ExecutablePath)
	if err != nil {
		return task.ErrIdentity
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(st, opened) {
		return task.ErrIdentity
	}
	began := time.Now()
	var before, after unix.Stat_t
	if unix.Fstat(int(f.Fd()), &before) != nil {
		return task.ErrIdentity
	}
	h := sha256.New()
	buffer := make([]byte, 32*1024)
	var written int64
	for {
		if ctx.Err() != nil {
			return task.ErrUnavailable
		}
		n, err := f.Read(buffer)
		written += int64(n)
		if written > st.Size() {
			return task.ErrIdentity
		}
		_, _ = h.Write(buffer[:n])
		if err == io.EOF {
			break
		}
		if err != nil || n == 0 {
			return task.ErrIdentity
		}
	}
	if written != st.Size() || hex.EncodeToString(h.Sum(nil)) != s.ExecutableSHA256 {
		return task.ErrIdentity
	}
	named, _, err := metadata(s.ExecutablePath)
	if err != nil || !os.SameFile(st, named) || named.Size() != st.Size() || named.ModTime() != st.ModTime() || named.Mode() != st.Mode() {
		return task.ErrIdentity
	}
	stamp := gitMetadataIdentity(before)
	if unix.Fstat(int(f.Fd()), &after) != nil || gitMetadataIdentity(after) != stamp {
		return task.ErrIdentity
	}
	if began.Sub(time.Unix(stamp.changed.Unix())) > settled {
		b.read.keep(measurement{s.ExecutablePath, s.ExecutableSHA256, stamp})
	}
	return nil
}

// scratchIdentity compares the qualified identity every time, so a directory
// swapped in before the first verification never becomes the boundary's baseline.
func scratchIdentity(s Selection) (string, error) {
	st, n, err := metadata(s.ScratchRoot)
	if err != nil || !st.IsDir() || st.Mode().Perm() != 0700 || n.Uid != uint32(os.Getuid()) ||
		(s.ScratchDevice != 0 || s.ScratchInode != 0) && (uint64(n.Dev) != s.ScratchDevice || n.Ino != s.ScratchInode) {
		return "", task.ErrIdentity
	}
	return identity(n), nil
}

func identity(n *syscall.Stat_t) string {
	return strconv.FormatUint(uint64(n.Dev), 10) + ":" + strconv.FormatUint(n.Ino, 10)
}

type nativeProcess struct {
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	stdout   io.ReadCloser
	stderr   io.ReadCloser
	once     sync.Once
	done     chan struct{}
	exited   bool // The child's own exit was observed; written before done closes.
	closeErr error
}

func (b *nativeBoundary) Launch(ctx context.Context, s Selection) (Process, error) {
	socket, err := b.verify(ctx, s, true)
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, task.ErrUnavailable
	}
	cmd := exec.Command(s.ExecutablePath, "app-server", "proxy", "--sock", socket)
	cmd.Dir = s.ScratchRoot
	cmd.Env = []string{"HOME=" + s.ScratchRoot, "PATH=" + childPath, "NO_COLOR=1", "TERM=dumb"}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, task.ErrUnavailable
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, task.ErrUnavailable
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, task.ErrUnavailable
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stderr.Close()
		return nil, task.ErrUnavailable
	}
	p := &nativeProcess{cmd: cmd, stdin: stdin, stdout: stdout, stderr: stderr, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		// A failed wait leaves no state: the collector ended, not the child.
		p.exited = cmd.ProcessState != nil && cmd.ProcessState.Pid() == cmd.Process.Pid
		close(p.done)
	}()
	// Discard diagnostics, with a finite lifetime/output bound. No profile,
	// auth, stdout payload or raw native stderr is returned to the caller.
	go func() {
		_, err := io.CopyN(io.Discard, stderr, 64*1024+1)
		if err == nil {
			_ = p.Close()
		}
	}()
	return p, nil
}

func (p *nativeProcess) Read(b []byte) (int, error) {
	return p.stdout.Read(b)
}

func (p *nativeProcess) Write(b []byte) (int, error) {
	return p.stdin.Write(b)
}

func (p *nativeProcess) Close() error {
	p.once.Do(func() {
		_ = p.stdin.Close()
		_ = p.stdout.Close()
		_ = p.stderr.Close()
		select {
		case <-p.done:
			return
		default:
		}
		// Exact owned child only. A refusal is final; never signal another PID,
		// escalate or relaunch after refusal/unknown cleanup.
		// A child that is already gone refused nothing: it can end between the
		// check above and the signal, and Wait alone says whether its exit was seen.
		if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
			p.closeErr = task.ErrUnknown
		}
	})
	return p.closeErr
}
func (p *nativeProcess) Wait(ctx context.Context) error {
	select {
	case <-p.done:
		if !p.exited {
			return task.ErrUnknown
		}
		return nil
	case <-ctx.Done():
		return task.ErrUnknown
	}
}
