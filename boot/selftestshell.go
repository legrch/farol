package boot

import (
	"context"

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
	start func(*selfTestRunLease) selftestinfra.ShellStart
}

func newSelfTestShell(owner *computerConnector, slot *connectorSlot, workspace, operation, call, cancelOperation string, kind selftestsvc.ShellKind) (*selfTestShell, error) {
	if owner == nil || slot == nil || owner.processes == nil || !desktop.ValidID(workspace) || !desktop.ValidID(operation) || !desktop.ValidID(call) || !desktop.ValidID(cancelOperation) || operation == cancelOperation || (kind != selftestsvc.ShellQuick && kind != selftestsvc.ShellCancel && kind != selftestsvc.ShellGitVersion) {
		return nil, connectorProcessRefusal("PROCESS_INPUT_INVALID")
	}
	execution, selectLaunch := slot.Execution(), owner.processes
	start := func(run *selfTestRunLease) selftestinfra.ShellStart {
		return func(ctx context.Context, input connectorShellRequest) (*processct.StartResponse, error) {
			return owner.startQualifiedShellForRun(ctx, slot, execution, operation, call, input, selectLaunch, run)
		}
	}
	process := selftestinfra.NewShell(selftestinfra.ShellConfig{Input: selftestsvc.ShellInput(kind, workspace), Cancellable: kind == selftestsvc.ShellCancel, Start: start(nil),
		Confirm: func(ctx context.Context) error { return owner.checkMutationSlot(ctx, slot, execution) },
		Read: func(ctx context.Context, request processct.ReadRequest) (*processct.ReadResponse, error) {
			return owner.observeProcess(ctx, slot, operation, request)
		},
		Cancel: func(ctx context.Context, handle string) (*processct.CancelResponse, error) {
			return owner.cancelProcess(ctx, slot, cancelOperation, operation, handle)
		}})
	return &selfTestShell{owner: owner, workspace: workspace, operation: operation, cancelOperation: cancelOperation, kind: kind, process: process, start: start}, nil
}
