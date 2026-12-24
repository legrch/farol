package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	processct "github.com/legrch/farol/apps/engine/modules/computer/contracts/process"
	"github.com/legrch/farol/transport/desktop"
)

// ShellCheck is one shell check's process over the already admitted
// connector slot it was selected on and the execution it had then.
type ShellCheck struct {
	connector                             Connector
	workspace, operation, cancelOperation string
	kind                                  selftestsvc.ShellKind
	process                               Process
	// start is the process start bound to a run, nil for none.
	start func(*processsvc.Run) ShellStart
}

// NewShell selects one check's process. It starts nothing.
func (c Connector) NewShell(workspace, operation, call, cancelOperation string, kind selftestsvc.ShellKind) (*ShellCheck, error) {
	if !c.present() || c.Launch == nil || c.Launch() == nil || !desktop.ValidID(workspace) || !desktop.ValidID(operation) || !desktop.ValidID(call) || !desktop.ValidID(cancelOperation) || operation == cancelOperation || (kind != selftestsvc.ShellQuick && kind != selftestsvc.ShellCancel && kind != selftestsvc.ShellGitVersion) {
		return nil, &processct.Failure{Code: "PROCESS_INPUT_INVALID", Outcome: "refused", Retry: "never"}
	}
	execution, launch := c.Slot.Execution(), c.Launch()
	start := func(run *processsvc.Run) ShellStart {
		return func(ctx context.Context, input client.ShellInput) (*processct.StartResponse, error) {
			return processct.ConnectorShell(c.Processes().Shell(ctx, processsvc.ShellCommand{Slot: c.Slot, OperationID: operation, CallID: call, Input: input,
				Select: launch, Run: run,
				Confirm: func(ctx context.Context) error { return c.Confirm(ctx, execution) }}))
		}
	}
	process := c.Bridge.Shell(ShellConfig{Input: selftestsvc.ShellInput(kind, workspace), Cancellable: kind == selftestsvc.ShellCancel, Start: start(nil),
		Confirm: func(ctx context.Context) error { return c.Confirm(ctx, execution) },
		Read: func(ctx context.Context, request processct.ReadRequest) (*processct.ReadResponse, error) {
			return processct.ConnectorRead(c.Processes().Read(ctx, processsvc.ReadQuery{Slot: c.Slot, OperationID: operation, Request: processsvc.OutputCommand(request)}))
		},
		Cancel: func(ctx context.Context, handle string) (*processct.CancelResponse, error) {
			return processct.ConnectorCancel(c.Processes().Cancel(ctx, processsvc.CancelCommand{Slot: c.Slot, CancelOperationID: cancelOperation, OperationID: operation, Handle: handle}))
		}})
	return &ShellCheck{connector: c, workspace: workspace, operation: operation, cancelOperation: cancelOperation, kind: kind, process: process, start: start}, nil
}

// Process is the check's own process.
func (s *ShellCheck) Process() Process { return s.process }

// Check runs the service's shell check over this one process. A connector
// without its ledger owner, which production never builds, has no service to
// check with: that is unknown, before any effect.
func (s *ShellCheck) Check(ctx context.Context) selftestsvc.CheckShellResult {
	service := s.connector.owner().Service
	if service == nil {
		return selftestsvc.CheckShellResult{Status: "unknown", Operation: s.operation}
	}
	out, _ := service.CheckShell(ctx, selftestsvc.CheckShellCommand{Process: s.process, Kind: s.kind, Operation: s.operation, CancelOperation: s.cancelOperation})
	return *out
}

// CheckForRun reserves this check inside the original whole-run fence and
// binds its process to run before it starts. A returned process result is
// not proof that its journal collector or descendants have settled; cleanup
// checks those owners itself.
func (s *ShellCheck) CheckForRun(ctx context.Context, run *selftestsvc.Run) selftestsvc.CheckShellResult {
	refused := selftestsvc.CheckShellResult{Status: "fail", Code: "PROCESS_UNAVAILABLE"}
	service := s.connector.owner().Service
	if service == nil || run == nil || ctx == nil || ctx.Err() != nil || s.workspace != run.Workspace() || s.operation == run.Operation() {
		return refused
	}
	call, err := service.BeginShell(ctx, selftestsvc.BeginShellCommand{Run: run, Claim: func() bool {
		return s.process.Bind(s.start(&processsvc.Run{Workspace: run.Workspace(), Owner: run.Owner(), Owns: func() bool {
			out, _ := service.Owns(context.Background(), selftestsvc.OwnsQuery{Run: run})
			return out.Owns
		}}))
	}})
	if err != nil {
		return refused
	}
	defer call.End()
	return s.Check(call.Context())
}
