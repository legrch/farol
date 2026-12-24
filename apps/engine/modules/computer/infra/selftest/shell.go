package selftest

import (
	"context"
	"errors"
	"sync"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	processct "github.com/legrch/farol/apps/engine/modules/computer/contracts/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// ShellStart starts one check's foreground process with input.
type ShellStart = func(context.Context, client.ShellInput) (*processct.StartResponse, error)

// ShellConfig is one shell check's process over its connector slot: its
// input, whether it may be cancelled, the start of its process, the check
// that the slot's selected execution is still live, and the read and
// cancel of its process by handle.
type ShellConfig struct {
	Input       client.ShellInput
	Cancellable bool
	Start       ShellStart
	Confirm     func(context.Context) error
	Read        func(context.Context, processct.ReadRequest) (*processct.ReadResponse, error)
	Cancel      func(ctx context.Context, handle string) (*processct.CancelResponse, error)
}

// Shell is the one foreground process of one shell check in an already
// admitted connector. It cannot be restored from history or moved to a
// replacement connector: it starts at most once, and cancels at most once.
// Every copy of a Shell is the same check.
type Shell struct{ s *shell }

type shell struct {
	mu                         sync.Mutex
	config                     ShellConfig
	attempted, cancelAttempted bool
	bound                      bool
	handle                     string
}

// NewShell returns the check's process.
func NewShell(config ShellConfig) Shell { return Shell{s: &shell{config: config}} }

// Bind replaces the check's start with start, once, before it starts. It
// reports false once the check started or was bound, or for a Shell
// NewShell did not return. It takes only the check's own lock.
func (s Shell) Bind(start ShellStart) bool {
	if s.s == nil || start == nil {
		return false
	}
	s.s.mu.Lock()
	defer s.s.mu.Unlock()
	if s.s.attempted || s.s.bound {
		return false
	}
	s.s.bound, s.s.config.Start = true, start
	return true
}

func refusal(code string) error {
	return &processct.Failure{Code: code, Outcome: "refused", Retry: "never"}
}

// Start starts the check's process at most once.
func (s Shell) Start(ctx context.Context) (*client.SelfTestShellStarted, error) {
	if s.s == nil {
		return nil, shellFailure(refusal("PROCESS_UNAVAILABLE"))
	}
	c := s.s
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.attempted {
		return nil, shellFailure(refusal("PROCESS_SELF_TEST_ALREADY_ATTEMPTED"))
	}
	c.attempted = true
	if c.config.Start == nil {
		return nil, shellFailure(refusal("PROCESS_UNAVAILABLE"))
	}
	out, err := c.config.Start(ctx, c.config.Input)
	if err != nil {
		return nil, shellFailure(err)
	}
	c.handle = out.Handle
	return &client.SelfTestShellStarted{Handle: out.Handle}, nil
}

// Read reads the started process from offset zero of each stream, under
// the slot's live execution.
func (s Shell) Read(ctx context.Context) (*client.SelfTestShellRead, error) {
	if s.s == nil {
		return nil, shellFailure(refusal("PROCESS_UNAVAILABLE"))
	}
	c := s.s
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.handle == "" || c.config.Confirm == nil || c.config.Read == nil {
		return nil, shellFailure(refusal("PROCESS_UNAVAILABLE"))
	}
	if err := c.config.Confirm(ctx); err != nil {
		return nil, shellFailure(err)
	}
	out, err := c.config.Read(ctx, processct.ReadRequest{Handle: c.handle})
	if err != nil {
		return nil, shellFailure(err)
	}
	return shellRead(out), nil
}

// Cancel cancels a cancellable check's started process at most once, under
// the slot's live execution.
func (s Shell) Cancel(ctx context.Context) (*client.SelfTestShellCancelled, error) {
	if s.s == nil {
		return nil, shellFailure(refusal("PROCESS_UNAVAILABLE"))
	}
	c := s.s
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.config.Cancellable || c.handle == "" || c.cancelAttempted || c.config.Confirm == nil || c.config.Cancel == nil {
		return nil, shellFailure(refusal("PROCESS_UNAVAILABLE"))
	}
	c.cancelAttempted = true
	if err := c.config.Confirm(ctx); err != nil {
		return nil, shellFailure(err)
	}
	out, err := c.config.Cancel(ctx, c.handle)
	if err != nil {
		return nil, shellFailure(err)
	}
	if out == nil {
		return nil, nil
	}
	return &client.SelfTestShellCancelled{Status: client.SelfTestCancelStatus(out.Status)}, nil
}

// shellFailure classifies a process error as the connector process outcome
// does: a contract Failure keeps its code, refused unless its outcome is
// unknown; an authority refusal keeps its code; anything else is an unknown
// outcome. Every process error reaches this bridge across the process
// contract boundary, which already maps the process service's own Failure.
func shellFailure(err error) error {
	var failure *processct.Failure
	if errors.As(err, &failure) {
		return &mutation.SelfTestShellFailure{Code: failure.Code, Refused: failure.Outcome != "outcome_unknown"}
	}
	var denied *authority.Failure
	if errors.As(err, &denied) {
		return &mutation.SelfTestShellFailure{Code: denied.Code, Refused: true}
	}
	return &mutation.SelfTestShellFailure{Code: "PROCESS_OUTCOME_UNKNOWN"}
}

func shellRead(out *processct.ReadResponse) *client.SelfTestShellRead {
	if out == nil {
		return nil
	}
	return &client.SelfTestShellRead{Handle: out.Handle, State: client.SelfTestProcessState(out.State), RootState: client.SelfTestRootState(out.RootState), Supervisor: client.SelfTestSupervisorState(out.Supervisor),
		RootWaited: out.RootWaited, ExitCode: out.ExitCode, ExitSignal: out.ExitSignal, GroupCleanup: client.SelfTestCleanup(out.GroupCleanup), DescendantCleanup: client.SelfTestCleanup(out.DescendantCleanup),
		StdoutBase64: out.StdoutBase64, StderrBase64: out.StderrBase64, StdoutOffset: out.StdoutOffset, StderrOffset: out.StderrOffset, StdoutNext: out.StdoutNext, StderrNext: out.StderrNext,
		StdoutBytes: out.StdoutBytes, StderrBytes: out.StderrBytes, OutputLimitReached: out.OutputLimitReached, OutputDrained: out.OutputDrained, CancelRequested: out.CancelRequested,
		TimedOut: out.TimedOut, AuthorityLost: out.AuthorityLost}
}
