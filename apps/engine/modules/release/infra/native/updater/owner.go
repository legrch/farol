package updater

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/channel"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/lock"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/probe"
	"golang.org/x/sys/unix"
)

// OwnedCustody is only for the explicit closed entry point whose initiator
// already holds both the promotion lease and the installation directory.
// Legacy closed and live entry points never inspect descriptor 9.
type OwnedCustody struct{ Custody }

const installationFD = 9

type ownedInput struct {
	client.UpdaterInput
	slot *os.File
}

func (i ownedInput) Close() error { return join(false, i.UpdaterInput.Close(), i.slot.Close()) }

type ownedLease struct {
	lease
	slot *os.File
}

func (c OwnedCustody) TakeClosed() (client.UpdaterInput, client.UpdaterChannels, client.UpdaterLease, error) {
	// Only an inherited directory is accepted. Do not wrap a descriptor reused
	// by the runtime when the launcher failed to supply the slot.
	var st unix.Stat_t
	flags, e := unix.FcntlInt(installationFD, unix.F_GETFD, 0)
	if e != nil || flags&unix.FD_CLOEXEC != 0 || unix.Fstat(installationFD, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || setCloseOnExec(installationFD) != nil {
		// Transfer the request, ACK and continuation to the common close
		// path even on refusal. No request byte is read and fd5 is borrowed.
		input, channels, held, err := c.Custody.TakeClosed()
		return input, channels, held, join(false, fail(false), err)
	}
	slot := os.NewFile(installationFD, "farol-inherited-applications")
	input, channels, held, err := c.Custody.TakeClosed()
	l, ok := held.(lease)
	if err != nil || !ok || input == nil || channels == nil {
		return input, channels, nil, join(false, fail(false), err, slot.Close())
	}
	return ownedInput{input, slot}, channels, ownedLease{l, slot}, nil
}

func (c OwnedCustody) AdmitClosed(borrowed client.UpdaterFiles, l client.UpdaterLease, r release.HelperRequest, expected []byte, until time.Time) (client.UpdaterAdmission, error) {
	f, err := files(borrowed)
	held, ok := l.(ownedLease)
	if err != nil || !ok || held.slot == nil {
		return nil, fail(false)
	}
	a, err := newClosedAdmission(f, held.file, r, expected, until)
	if err != nil {
		return nil, err
	}
	a.transferred = held.slot
	return a, nil
}

var _ client.OwnedExchange = OwnedSender{}

// OwnedSender performs one exchange while lending the caller's two owners.
// Start must synchronously transfer the borrowed descriptors to one trusted child
// and return its measured identity. Defer both original closes even on failure.
// The callback context bounds startup only. The process must have a separate
// lifetime: cancellation after a successful exchange must not kill it.
// StartOwned closes the originals before continuation on the success path.
type OwnedSender struct {
	Promotion *lock.Lease
	Slot      *lock.Slot
	Start     func(context.Context, []*os.File) (release.HelperSelfIdentity, error)
}

func (s OwnedSender) Exchange(ctx context.Context, request []byte, expected release.HelperIdentity,
	inspect func(context.Context) error, before func(context.Context, release.HelperSelfIdentity) error,
	confirm func(context.Context, release.HelperSelfIdentity, []byte) ([]byte, error)) (result error) {
	if ctx == nil || s.Promotion == nil || s.Slot == nil || s.Start == nil || inspect == nil || before == nil || confirm == nil {
		return fail(false)
	}
	parent, err := channel.NewParent()
	if err != nil {
		return fail(false, err)
	}
	started := false
	defer func() { result = join(started, result, parent.Close()) }()
	var identity release.HelperSelfIdentity
	err = lock.StartOwned(ctx, s.Promotion, s.Slot, lock.Identity(expected),
		func(active context.Context, promotion, slot *os.File) ([]byte, error) {
			if err := inspect(active); err != nil {
				return nil, err
			}
			return parent.Exchange(active, request, func(req, ack, continuation *os.File) error {
				started = true
				var err error
				identity, err = s.Start(active, []*os.File{req, ack, promotion, continuation, nil, nil, slot})
				if err != nil {
					return err
				}
				if identity.PID <= 1 || identity.ProcessStart == "" {
					return fail(true)
				}
				return active.Err()
			}, func() error { return before(active, identity) })
		},
		func(active context.Context, ack []byte) ([]byte, error) { return confirm(active, identity, ack) },
		func(active context.Context, frame []byte) error { return parent.Continue(active, frame) },
	)
	return join(started, err)
}

var _ client.ClosedProcess = (*ChildExit)(nil)

// ChildExit owns one already-started process independently of startup
// cancellation. Copies share its original waiter and single delivery attempt.
type ChildExit struct{ state *childExitState }

type childExitState struct {
	mu        sync.Mutex
	output    *probe.Output
	done      chan struct{}
	requested bool
	helper    release.HelperSelfIdentity
	retained  bool
	reaped    bool
	exit      client.ClosedExit
}

func NewChildExit() *ChildExit {
	return &ChildExit{state: &childExitState{output: probe.NewOutput()}}
}

// Output attaches to stdout before Start. Keep diagnostics separate.
func (c *ChildExit) Output() io.Writer { return c.state.output }

// Retain takes sole responsibility for Wait even if measuring the start
// token failed. No identity or protocol failure may orphan the original child.
// The trusted launcher uses a non-cancelling command and bounds pipe cleanup.
func (c *ChildExit) Retain(cmd *exec.Cmd, helper release.HelperSelfIdentity) error {
	if c == nil || c.state == nil || cmd == nil || cmd.Process == nil {
		return fail(true)
	}
	s := c.state
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done != nil {
		return fail(true)
	}
	s.done = make(chan struct{})
	s.helper = helper
	s.retained = cmd.Stdout == s.output && cmd.Stderr != s.output && cmd.Cancel == nil && cmd.WaitDelay > 0 &&
		helper.PID > 1 && int64(cmd.Process.Pid) == helper.PID && helper.ProcessStart != ""
	go s.reap(cmd)
	if !s.retained {
		return fail(true)
	}
	return nil
}

func (s *childExitState) reap(cmd *exec.Cmd) {
	defer close(s.done)
	err := cmd.Wait()
	s.reaped = cmd.ProcessState != nil
	if !s.retained || !s.reaped || !cmd.ProcessState.Exited() || int64(cmd.ProcessState.Pid()) != s.helper.PID {
		return
	}
	var exited *exec.ExitError
	if err != nil && !errors.As(err, &exited) {
		return
	}
	data, ok := s.output.Bytes()
	if !ok {
		return
	}
	code := cmd.ProcessState.ExitCode()
	s.exit = client.ClosedExit{Helper: s.helper, Code: &code, Output: data}
}

// Join can wait for cleanup after a lost response. It never returns a late
// protocol result, restarts a wait or terminates the child.
func (c *ChildExit) Join(ctx context.Context) error {
	if c == nil || c.state == nil || ctx == nil || ctx.Err() != nil {
		return fail(true)
	}
	s := c.state
	s.mu.Lock()
	done := s.done
	s.mu.Unlock()
	if done == nil {
		return fail(true)
	}
	select {
	case <-ctx.Done():
		return fail(true, ctx.Err())
	case <-done:
		if !s.reaped || ctx.Err() != nil {
			return fail(true, ctx.Err())
		}
		return nil
	}
}

func (c *ChildExit) WaitClosed(ctx context.Context, helper release.HelperSelfIdentity) (client.ClosedExit, error) {
	if c == nil || c.state == nil {
		return client.ClosedExit{}, fail(true)
	}
	s := c.state
	s.mu.Lock()
	allowed := !s.requested && s.retained && s.helper == helper
	s.requested = true
	s.mu.Unlock()
	if !allowed || ctx == nil {
		return client.ClosedExit{}, fail(true)
	}
	until, ok := ctx.Deadline()
	if !ok || !time.Now().Before(until) {
		return client.ClosedExit{}, fail(true)
	}
	if err := c.Join(ctx); err != nil {
		return client.ClosedExit{}, err
	}
	if s.exit.Code == nil || ctx.Err() != nil || !time.Now().Before(until) {
		return client.ClosedExit{}, fail(true)
	}
	return s.exit, nil
}
