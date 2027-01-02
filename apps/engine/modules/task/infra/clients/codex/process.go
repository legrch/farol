//go:build darwin || linux

package codex

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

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
		return &nativeBoundary{
			identities: map[string]string{},
			read:       shared,
			sockets:    sockets,
		}
	}, shared.reads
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
		return nil, domain.ErrUnavailable
	}
	cmd := exec.Command(s.ExecutablePath, "app-server", "proxy", "--sock", socket)
	cmd.Dir = s.ScratchRoot
	cmd.Env = []string{"HOME=" + s.ScratchRoot, "PATH=" + childPath, "NO_COLOR=1", "TERM=dumb"}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, domain.ErrUnavailable
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, domain.ErrUnavailable
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, domain.ErrUnavailable
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stderr.Close()
		return nil, domain.ErrUnavailable
	}
	p := &nativeProcess{
		cmd:    cmd,
		stdin:  stdin,
		stdout: stdout,
		stderr: stderr,
		done:   make(chan struct{}),
	}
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
			p.closeErr = domain.ErrUnknown
		}
	})
	return p.closeErr
}

func (p *nativeProcess) Wait(ctx context.Context) error {
	select {
	case <-p.done:
		if !p.exited {
			return domain.ErrUnknown
		}
		return nil
	case <-ctx.Done():
		return domain.ErrUnknown
	}
}
