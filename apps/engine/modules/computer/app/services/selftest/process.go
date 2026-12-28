package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// ShellCheck is the one foreground process of one shell check in an already
// admitted connector. It cannot be restored from history or moved to a
// replacement connector: it starts at most once, and cancels at most once.
// Every copy of a ShellCheck is the same check.
type ShellCheck struct {
	connector                             Connector
	workspace, operation, cancelOperation string
	kind                                  ShellKind
	s                                     *shellState
}

var _ ShellProcess = (*ShellCheck)(nil)

// shellState is one check's process behind every copy of it; its own Gate
// guards every field but process and cancellable.
type shellState struct {
	gate                       Gate
	process                    capability.SelfTestProcess
	cancellable                bool
	attempted, cancelAttempted bool
	// run is the run the start is bound to, nil for none.
	run    *capability.SelfTestRun
	handle string
}

func refused(code string) error { return &ShellFailure{Code: code, Refused: true} }

// NewShell selects one check's process. It starts nothing.
func (c Connector) NewShell(workspace, operation, call, cancelOperation string, kind ShellKind) (*ShellCheck, error) {
	if !c.present() || c.Commands == nil || c.Gate == nil || !c.valid(workspace) || !c.valid(operation) || !c.valid(call) || !c.valid(cancelOperation) || operation == cancelOperation || (kind != ShellQuick && kind != ShellCancel && kind != ShellGitVersion) {
		return nil, refused("PROCESS_INPUT_INVALID")
	}
	process, composed := c.Commands.Select(client.SelfTestCommand{OperationID: operation, CallID: call, CancelOperationID: cancelOperation, Input: ShellInput(kind, workspace)})
	if !composed {
		return nil, refused("PROCESS_INPUT_INVALID")
	}
	return &ShellCheck{connector: c, workspace: workspace, operation: operation, cancelOperation: cancelOperation, kind: kind,
		s: &shellState{gate: c.Gate(), process: process, cancellable: kind == ShellCancel}}, nil
}

// bind binds the check's start to run, once, before it starts. It reports false
// once the check started or was bound. It takes only the check's own lock.
func (s *ShellCheck) bind(run *capability.SelfTestRun) bool {
	if s.s == nil || run == nil {
		return false
	}
	s.s.gate.Lock()
	defer s.s.gate.Unlock()
	if s.s.attempted || s.s.run != nil {
		return false
	}
	s.s.run = run
	return true
}

// Start starts the check's process at most once.
func (s *ShellCheck) Start(ctx context.Context) (*ShellStarted, error) {
	c := s.s
	if c == nil {
		return nil, refused("PROCESS_UNAVAILABLE")
	}
	c.gate.Lock()
	defer c.gate.Unlock()
	if c.attempted {
		return nil, refused("PROCESS_SELF_TEST_ALREADY_ATTEMPTED")
	}
	c.attempted = true
	out, err := c.process.Start(ctx, c.run)
	if err != nil {
		return nil, err
	}
	c.handle = out.Handle
	return out, nil
}

// Read reads the started process from offset zero of each stream, under
// the slot's live execution.
func (s *ShellCheck) Read(ctx context.Context) (*ShellRead, error) {
	c := s.s
	if c == nil {
		return nil, refused("PROCESS_UNAVAILABLE")
	}
	c.gate.Lock()
	defer c.gate.Unlock()
	if c.handle == "" {
		return nil, refused("PROCESS_UNAVAILABLE")
	}
	return c.process.Read(ctx, c.handle)
}

// Cancel cancels a cancellable check's started process at most once, under
// the slot's live execution. A failed confirmation still consumes the one
// cancellation.
func (s *ShellCheck) Cancel(ctx context.Context) (*ShellCancelled, error) {
	c := s.s
	if c == nil {
		return nil, refused("PROCESS_UNAVAILABLE")
	}
	c.gate.Lock()
	defer c.gate.Unlock()
	if !c.cancellable || c.handle == "" || c.cancelAttempted {
		return nil, refused("PROCESS_UNAVAILABLE")
	}
	c.cancelAttempted = true
	return c.process.Cancel(ctx, c.handle)
}

// Check runs the service's shell check over this one process. A connector
// without its ledger owner, which production never builds, has no service to
// check with: that is unknown, before any effect.
func (s *ShellCheck) Check(ctx context.Context) CheckShellResult {
	service := s.connector.scratch().Service
	if service == nil {
		return CheckShellResult{Status: "unknown", Operation: s.operation}
	}
	out, _ := service.CheckShell(ctx, CheckShellCommand{Process: s, Kind: s.kind, Operation: s.operation, CancelOperation: s.cancelOperation})
	return *out
}

// CheckForRun reserves this check inside the original whole-run fence and
// binds its process to run before it starts. A returned process result is
// not proof that its journal collector or descendants have settled; cleanup
// checks those owners itself.
func (s *ShellCheck) CheckForRun(ctx context.Context, run *Run) CheckShellResult {
	refused := CheckShellResult{Status: "fail", Code: "PROCESS_UNAVAILABLE"}
	service := s.connector.scratch().Service
	if service == nil || run == nil || ctx == nil || ctx.Err() != nil || s.workspace != run.Workspace() || s.operation == run.Operation() {
		return refused
	}
	call, err := service.BeginShell(ctx, BeginShellCommand{Run: run, Claim: func() bool {
		return s.bind(&capability.SelfTestRun{Workspace: run.Workspace(), OperationID: run.Operation(), Owner: run.Owner(), Owns: service.owns(run)})
	}})
	if err != nil {
		return refused
	}
	defer call.End()
	return s.Check(call.Context())
}
