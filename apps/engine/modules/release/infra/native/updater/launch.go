package updater

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"syscall"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/channel"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/verification"
	"github.com/legrch/farol/pkg/trace"
)

const liveMode = "run-live-release-helper"

// neverRan is the proof in an error of Start that no program ran. Start has no
// process when it gives one, whether the fork, the exec or a file or pipe that it
// opened before them was refused. After any other error the outcome stays unknown.
func neverRan(refused error) *updaterdomain.NotStarted {
	var errno syscall.Errno
	if !errors.As(refused, &errno) || !slices.Contains([]syscall.Errno{syscall.ENOENT, syscall.EACCES, syscall.EPERM, syscall.ENOEXEC,
		syscall.ENOMEM, syscall.EAGAIN, syscall.EMFILE, syscall.ENFILE}, errno) {
		return nil
	}
	code := -int(errno)
	return &updaterdomain.NotStarted{Reason: "helper_spawn_failed", Code: &code}
}

// LiveProcess starts the live helper from the private image of the running
// build. It shares the start measurement and the original waiter with
// OwnedProcess, and nothing of the helper's life depends on its caller.
type LiveProcess struct{ state *liveProcessState }

type liveProcessState struct {
	*ownedProcessState
	open  func(context.Context, release.Build) (liveImage, error)
	image liveImage
}

type liveImage interface {
	executable
	Close() error
}

var _ client.LiveProcess = (*LiveProcess)(nil)

// NewLiveProcess admits one attempt with the image that is selected then.
func NewLiveProcess(image *verification.Image) *LiveProcess {
	s := &liveProcessState{ownedProcessState: newOwnedState()}
	if image != nil && (runtime.GOOS == "darwin" || trace.On) {
		s.open = func(ctx context.Context, running release.Build) (liveImage, error) {
			captured, err := image.Helper(ctx, running)
			if err != nil {
				return nil, err
			}
			return captured, nil
		}
	}
	return &LiveProcess{state: s}
}

func (p *LiveProcess) Exchange(ctx context.Context, request []byte, running release.Build, inspect func(context.Context) error, named func(int64) error,
	before func(context.Context, release.HelperSelfIdentity) error) (ack []byte, result error) {
	if p == nil || p.state == nil || !p.state.attempted.CompareAndSwap(false, true) {
		return nil, fail(true)
	}
	s := p.state
	defer close(s.started)
	if ctx == nil || s.open == nil || inspect == nil || named == nil || before == nil {
		return nil, &updaterdomain.NotStarted{Reason: "helper_preflight_failed"}
	}
	until, ok := ctx.Deadline()
	if !ok {
		return nil, &updaterdomain.NotStarted{Reason: "helper_preflight_failed"}
	}
	if bound(ctx, until, time.Now) != nil {
		return nil, ended(ctx, until)
	}
	image, err := s.open(ctx, running)
	if err != nil || image == nil {
		return nil, ended(ctx, until)
	}
	s.image, s.target = image, running
	parent, err := channel.NewParent()
	if err != nil {
		return nil, ended(ctx, until)
	}
	defer func() {
		// Without a success this closes the request unwritten or cut off.
		if closeErr := parent.Close(); s.launched {
			result = join(true, result, closeErr)
		}
		if result != nil {
			ack = nil
		}
	}()
	var cmd *exec.Cmd
	var refused error
	retained := false
	ack, err = parent.Exchange(ctx, request, func(req, ack, _ *os.File) error {
		err := image.WithExecutable(ctx, running, func(path string) error {
			if err := inspect(ctx); err != nil {
				return err
			}
			cmd = helperCommand(path, liveMode, []*os.File{req, ack}, s.exit.Output())
			if err := bound(ctx, until, time.Now); err != nil {
				return err
			}
			trace.Step("spawn " + liveMode)
			if refused = cmd.Start(); refused != nil {
				return refused
			}
			s.launched = true
			trace.Step("spawned " + liveMode)
			return nil
		})
		if s.launched {
			// The next start of Farol needs the process ID more than any
			// answer: write it even if the image or the caller is lost.
			err = errors.Join(err, named(int64(cmd.Process.Pid)))
		}
		return err
	}, func() error {
		retained = true
		helper, err := s.identify(ctx, until, cmd)
		if err != nil {
			return err
		}
		s.identified = true
		return before(ctx, helper)
	})
	switch {
	case s.launched && !retained:
		// Nobody measured this child, but its exit is still waited for.
		return nil, join(true, err, s.exit.Retain(cmd, release.HelperSelfIdentity{PID: int64(cmd.Process.Pid)}))
	case s.launched:
		return ack, join(true, err)
	case refused != nil:
		if never := neverRan(refused); never != nil {
			return nil, never
		}
		return nil, fail(true, refused)
	}
	return nil, ended(ctx, until)
}

// ended says why a launch stopped before its start.
func ended(ctx context.Context, until time.Time) error {
	reason := "helper_preflight_failed"
	if errors.Is(ctx.Err(), context.Canceled) {
		reason = "quit_effect_not_allowed"
	} else if ctx.Err() != nil || !time.Now().Before(until) {
		reason = "quit_deadline_expired"
	}
	return &updaterdomain.NotStarted{Reason: reason}
}

func (p *LiveProcess) WaitClosed(ctx context.Context, helper release.HelperSelfIdentity) (client.ClosedExit, error) {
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

func (p *LiveProcess) Close() error {
	if p == nil || p.state == nil || p.state.image == nil {
		return nil
	}
	return p.state.image.Close()
}
