package boot

import (
	"context"

	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	processct "github.com/legrch/farol/modules/computer/contracts/process"
	selftestinfra "github.com/legrch/farol/modules/computer/infra/selftest"
	"github.com/legrch/farol/transport/desktop"
)

// selfTestShell wires one shell check's process bridge to the already
// admitted connector slot it was selected on and its execution then.
type selfTestShell struct {
	owner                                 *computerConnector
	workspace, operation, cancelOperation string
	kind                                  selftestsvc.ShellKind
	process                               selftestinfra.Shell
	// start is the process start bound to a run, nil for none.
	start func(*processsvc.Run) selftestinfra.ShellStart
}

func newSelfTestShell(owner *computerConnector, slot *connectorSlot, workspace, operation, call, cancelOperation string, kind selftestsvc.ShellKind) (*selfTestShell, error) {
	if owner == nil || slot == nil || owner.processes == nil || !desktop.ValidID(workspace) || !desktop.ValidID(operation) || !desktop.ValidID(call) || !desktop.ValidID(cancelOperation) || operation == cancelOperation || (kind != selftestsvc.ShellQuick && kind != selftestsvc.ShellCancel && kind != selftestsvc.ShellGitVersion) {
		return nil, connectorProcessRefusal("PROCESS_INPUT_INVALID")
	}
	execution, selectLaunch := slot.Execution(), owner.processes
	start := func(run *processsvc.Run) selftestinfra.ShellStart {
		return func(ctx context.Context, input connectorShellRequest) (*processct.StartResponse, error) {
			return processct.ConnectorShell(owner.processConnector().Shell(ctx, processsvc.ShellCommand{Slot: owner.processSlot(slot), OperationID: operation, CallID: call, Input: input,
				Select: shellSelection(selectLaunch), Run: run,
				Confirm: func(ctx context.Context) error { return owner.checkMutationSlot(ctx, slot, execution) }}))
		}
	}
	process := selftestinfra.NewShell(selftestinfra.ShellConfig{Input: selftestsvc.ShellInput(kind, workspace), Cancellable: kind == selftestsvc.ShellCancel, Start: start(nil),
		Confirm: func(ctx context.Context) error { return owner.checkMutationSlot(ctx, slot, execution) },
		Read: func(ctx context.Context, request processct.ReadRequest) (*processct.ReadResponse, error) {
			return processct.ConnectorRead(owner.processConnector().Read(ctx, processsvc.ReadQuery{Slot: owner.processSlot(slot), OperationID: operation, Request: processsvc.ReadRequest(request)}))
		},
		Cancel: func(ctx context.Context, handle string) (*processct.CancelResponse, error) {
			return processct.ConnectorCancel(owner.processConnector().Cancel(ctx, processsvc.CancelCommand{Slot: owner.processSlot(slot), CancelOperationID: cancelOperation, OperationID: operation, Handle: handle}))
		}})
	return &selfTestShell{owner: owner, workspace: workspace, operation: operation, cancelOperation: cancelOperation, kind: kind, process: process, start: start}, nil
}
