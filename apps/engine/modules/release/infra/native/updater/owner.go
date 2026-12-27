package updater

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/channel"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/lock"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/probe"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/verification"
	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

// OwnedCustody is only for the explicit closed entry point whose initiator
// already holds both the promotion lease and the installation directory.
// Legacy closed and live entry points never inspect descriptors 7–9.
type OwnedCustody struct{ Custody }

const (
	profileFD      = 7
	memberFD       = 8
	installationFD = 9
)

// Only the dedicated one-shot command inherits these two extra lifetime
// references. They are retained until process exit, never adopted as an
// authority to act. The trusted launcher checks both named claims again
// before request exposure and continuation. Do not flock or unlock them.
func retainProfile() error {
	promotion, err := descriptor.Stat(leaseFD)
	if err != nil {
		return fail(false, err)
	}
	var first unix.Stat_t
	for _, fd := range []int{profileFD, memberFD} {
		flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
		if err != nil || flags&unix.FD_CLOEXEC != 0 {
			return fail(false, err)
		}
		st, err := descriptor.Stat(fd)
		if err != nil || !descriptor.Private(st, unix.S_IFREG, 0600, uint32(os.Geteuid())) ||
			descriptor.Same(st, promotion) || fd == memberFD && descriptor.Same(st, first) {
			return fail(false, err)
		}
		if err = setCloseOnExec(uintptr(fd)); err != nil {
			return fail(false, err)
		}
		first = st
	}
	return nil
}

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
	if e != nil || flags&unix.FD_CLOEXEC != 0 || retainProfile() != nil || unix.Fstat(installationFD, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || setCloseOnExec(installationFD) != nil {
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
	Start     func(context.Context, release.Build, []*os.File) (release.HelperSelfIdentity, error)
}

func (s OwnedSender) Exchange(ctx context.Context, request []byte, expected release.HelperIdentity, target release.Build,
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
				identity, err = s.Start(active, target, []*os.File{req, ack, promotion, continuation, nil, nil, slot})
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

// OwnedProcess borrows the trusted target image through final observation.
// Its startup context bounds identification; it never owns the child's life.
// No command line, environment, executable or process token comes from the UI.
type OwnedProcess struct{ state *ownedProcessState }

type ownedProcessState struct {
	image      executable
	exit       *ChildExit
	attempted  atomic.Bool
	started    chan struct{}
	launched   bool
	identified bool
	target     release.Build
	probeDone  chan struct{}
	probeErr   error
	// probe replaces the native measurement in portable tests only.
	probe func(pid int) (startProbe, error)
}

// executable brackets one use of a measured engine with fresh measurements.
type executable interface {
	WithExecutable(context.Context, release.Build, func(string) error) error
}

// startProbe measures the start of one process.
type startProbe interface {
	Observe(context.Context, time.Time) (client.ProcessObservation, error)
	Join() error
}

var _ client.ClosedProcess = (*OwnedProcess)(nil)

func newOwnedState() *ownedProcessState {
	return &ownedProcessState{exit: NewChildExit(), started: make(chan struct{}), probe: func(pid int) (startProbe, error) { return probe.New(pid) }}
}

func NewOwnedProcess(image *verification.Target) *OwnedProcess {
	s := newOwnedState()
	if image != nil {
		pinned := *image
		s.image = &pinned
	}
	return &OwnedProcess{state: s}
}

// Only the dedicated owned command accepts all four locks.
func ownedCommand(executable string, files []*os.File, stdout io.Writer) *exec.Cmd {
	return helperCommand(executable, "run-owned-release-helper", files, stdout)
}

// Keep the helper detached from the terminal and from this process, and do not
// inherit ambient launch configuration. No context may ever end it.
func helperCommand(executable, mode string, files []*os.File, stdout io.Writer) *exec.Cmd {
	cmd := exec.Command(executable, mode)
	cmd.Dir = "/"
	cmd.Env = []string{"LANG=C.UTF-8", "PATH=/usr/bin:/bin"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.ExtraFiles = append([]*os.File(nil), files...)
	cmd.Stdout = stdout
	cmd.WaitDelay = time.Second
	return cmd
}

func (p *OwnedProcess) Start(ctx context.Context, target release.Build, files []*os.File) (release.HelperSelfIdentity, error) {
	if p == nil || p.state == nil || !p.state.attempted.CompareAndSwap(false, true) {
		return release.HelperSelfIdentity{}, fail(true)
	}
	s := p.state
	defer close(s.started)
	if runtime.GOOS != "darwin" || ctx == nil || s.image == nil || len(files) != 7 || files[0] == nil || files[1] == nil || files[2] == nil || files[3] == nil || files[4] == nil || files[5] == nil || files[6] == nil {
		return release.HelperSelfIdentity{}, fail(false)
	}
	until, ok := ctx.Deadline()
	if !ok || bound(ctx, until, time.Now) != nil {
		return release.HelperSelfIdentity{}, fail(false)
	}
	s.target = target
	var helper release.HelperSelfIdentity
	err := s.image.WithExecutable(ctx, target, func(executable string) (err error) {
		cmd := ownedCommand(executable, files, s.exit.Output())
		if err = bound(ctx, until, time.Now); err != nil {
			return err
		}
		if err = cmd.Start(); err != nil {
			return err
		}
		helper, err = s.identify(ctx, until, cmd)
		return err
	})
	if err != nil {
		return release.HelperSelfIdentity{}, fail(s.launched, err)
	}
	if err = bound(ctx, until, time.Now); err != nil {
		return release.HelperSelfIdentity{}, fail(true, err)
	}
	s.identified = true
	return helper, nil
}

// identify owns a freshly launched child before the first probe. Wait is
// retained on every exit path, even if the probe itself fails. No request
// will reach an unmeasured child.
func (s *ownedProcessState) identify(ctx context.Context, until time.Time, cmd *exec.Cmd) (helper release.HelperSelfIdentity, err error) {
	s.launched = true
	defer func() { err = join(true, err, s.exit.Retain(cmd, helper)) }()
	helper.PID = int64(cmd.Process.Pid)
	pr, err := s.probe(cmd.Process.Pid)
	if err != nil {
		return helper, err
	}
	s.probeDone = make(chan struct{})
	got, err := pr.Observe(ctx, until)
	go func() { defer close(s.probeDone); s.probeErr = pr.Join() }()
	if err != nil || got.Presence != client.ProcessPresent || got.Start == "" {
		return helper, fail(true, err)
	}
	if err = s.joinProbe(ctx); err != nil {
		return helper, fail(true, err)
	}
	helper.ProcessStart = got.Start
	return helper, bound(ctx, until, time.Now)
}

func (s *ownedProcessState) joinProbe(ctx context.Context) error {
	if s.probeDone == nil {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.probeDone:
		return s.probeErr
	}
}

// Join waits only for cleanup. A timed-out observation remains unknown, even
// when both the retained child and its identification probe have since ended.
func (p *OwnedProcess) Join(ctx context.Context) error {
	if p == nil || p.state == nil || ctx == nil {
		return fail(true)
	}
	s := p.state
	if !s.attempted.Load() {
		return nil
	}
	select {
	case <-ctx.Done():
		return fail(true, ctx.Err())
	case <-s.started:
	}
	if !s.launched {
		return nil
	}
	return join(true, s.exit.Join(ctx), s.joinProbe(ctx))
}

func (p *OwnedProcess) WaitClosed(ctx context.Context, helper release.HelperSelfIdentity) (client.ClosedExit, error) {
	if p == nil || p.state == nil || ctx == nil {
		return client.ClosedExit{}, fail(true)
	}
	s := p.state
	select {
	case <-s.started:
	default:
		return client.ClosedExit{}, fail(true)
	}
	if !s.identified {
		return client.ClosedExit{}, fail(true)
	}
	return s.waitClosed(ctx, helper, func() error {
		return s.image.WithExecutable(ctx, s.target, func(string) error { return nil })
	})
}

func (s *ownedProcessState) waitClosed(ctx context.Context, helper release.HelperSelfIdentity, remeasure func() error) (client.ClosedExit, error) {
	until, _ := ctx.Deadline()
	exit, err := s.exit.WaitClosed(ctx, helper)
	if err != nil {
		return client.ClosedExit{}, err
	}
	if err = s.joinProbe(ctx); err != nil {
		return client.ClosedExit{}, fail(true, err)
	}
	if err = remeasure(); err != nil {
		return client.ClosedExit{}, fail(true, err)
	}
	if err = bound(ctx, until, time.Now); err != nil {
		return client.ClosedExit{}, fail(true, err)
	}
	return exit, nil
}
