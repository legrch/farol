package container

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/port"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	selftestdesktop "github.com/legrch/farol/modules/computer/desktop/selftest"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/transport/desktop"
)

// The names below reach the self-test adapter through the connector and the
// ledger owner this package composes, so the composed tests keep one short
// form for each operation.

type selfTestRunLease = selftestsvc.Run

// The plan versions' operation IDs, derived under the desktop ID syntax.
func selfTestIDsV1(run string) (selftestsvc.IDs, bool) {
	return selftestsvc.DeriveIDs(run, 1, desktop.ValidID)
}

func selfTestIDsV2(run string) (selftestsvc.IDs, bool) {
	return selftestsvc.DeriveIDs(run, 2, desktop.ValidID)
}

func selfTestIDsV3(run string) (selftestsvc.IDs, bool) {
	return selftestsvc.DeriveIDs(run, 3, desktop.ValidID)
}

func selfTestIDsV4(run string) (selftestsvc.IDs, bool) {
	return selftestsvc.DeriveIDs(run, 4, desktop.ValidID)
}

// selfTest is the self-test over one slot of this connector.
func (s *computerConnector) selfTest(slot *connectordesktop.Slot) selftestdesktop.Connector {
	return s.root.selfTest(s.Connector).Over(slot)
}

func (s *computerConnector) reservedSelfTest(slot *connectordesktop.Slot, workspace, operation string, publication connectordomain.Publication) (*selftestsvc.Execution, error) {
	return s.selfTest(slot).Reserved(workspace, operation, publication)
}

// selfTestShell is one shell check beside the connector it was selected on.
type selfTestShell struct {
	owner   *computerConnector
	process selftestdesktop.Process
	*selftestdesktop.ShellCheck
}

func newSelfTestShell(owner *computerConnector, slot *connectordesktop.Slot, workspace, operation, call, cancelOperation string, kind selftestsvc.ShellKind) (*selfTestShell, error) {
	check, err := owner.selfTest(slot).NewShell(workspace, operation, call, cancelOperation, kind)
	if err != nil {
		return nil, err
	}
	return &selfTestShell{owner: owner, process: check.Process(), ShellCheck: check}, nil
}

func (s *selfTestShell) check(ctx context.Context) selftestsvc.CheckShellResult { return s.Check(ctx) }

// beginSelfTestStage only reserves the gate. It does not authorize, admit or
// execute a mutation. The caller must already own the original admitted
// attempt.
func (s *SettingsMutationIngress) beginSelfTestStage(ctx context.Context, operation string) (*selftestsvc.Stage, error) {
	return s.beginSelfTestStageBound(ctx, operation, "")
}

func (s *SettingsMutationIngress) beginSelfTestStageBound(ctx context.Context, operation, workspace string) (*selftestsvc.Stage, error) {
	out, err := s.selftest.BeginStage(ctx, selftestsvc.BeginStageCommand{OperationID: operation, Workspace: workspace})
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	return out.Stage, nil
}

// withSelfTestStage is the synchronous fixture of the gate tests.
func (s *SettingsMutationIngress) withSelfTestStage(ctx context.Context, operation string, use func(context.Context, int, port.Root) error, finish func(error) error) error {
	lease, err := s.beginSelfTestStage(ctx, operation)
	if err != nil {
		return err
	}
	defer lease.Release()
	err = lease.Run(use)
	if err == selftestsvc.ErrUnavailable {
		err = workspacect.StoreUnavailable()
	}
	return finish(err)
}
