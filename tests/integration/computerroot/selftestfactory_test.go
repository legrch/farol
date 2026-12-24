package computerroot_test

import (
	"context"
	"testing"

	"github.com/legrch/farol/modules/computer/app/port"
	computerrepo "github.com/legrch/farol/modules/computer/app/ports/repo"
	mutationsvc "github.com/legrch/farol/modules/computer/app/services/mutation"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	selftestdesktop "github.com/legrch/farol/modules/computer/desktop/selftest"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	state "github.com/legrch/farol/modules/computer/domain/mutation"
	"github.com/legrch/farol/transport/desktop"
)

type factoryJournal struct {
	*chatMutationJournal
	*durablePlanStore
}

// Injected connector and storage. This verifies selection, not native effects.
func TestSelfTestFactorySelectsExactConnectorWithoutAdmission(t *testing.T) {
	s, _, journal, native, in := connectorMutationFixture(t)
	store := &factoryJournal{chatMutationJournal: journal, durablePlanStore: &durablePlanStore{}}
	s.mutations().dependencies.Repository = store
	const id = "00000000-0000-4000-8000-000000000001"
	execution, err := s.newConnectorSelfTest(context.Background(), connectorSlotHandle(t, s), "work", id, connectordesktop.PublicationFromWire(in.Publication))
	if err != nil || execution == nil || execution.Binding().Identity.OperationID != id || execution.Binding().WorkspaceID != "work" || execution.Binding().Version != 4 || store.durablePlanStore.admits != 0 || journal.admits != 0 || native.calls != 0 {
		t.Fatal("factory selected or admitted incorrectly", err)
	}
	if err := selftestsvc.PreflightOf(execution)(context.Background()); err != nil {
		t.Fatal("current owner refused", err)
	}
	changed := in.Publication
	changed.Generation = "99"
	if out, err := s.newConnectorSelfTest(context.Background(), connectorSlotHandle(t, s), "work", id, connectordesktop.PublicationFromWire(changed)); err == nil || out != nil {
		t.Fatal("changed publication accepted")
	}
	if _, err := s.newConnectorSelfTest(context.Background(), connectorSlotHandle(t, s), "work", "invalid", connectordesktop.PublicationFromWire(in.Publication)); err == nil {
		t.Fatal("invalid identity accepted")
	}
	connectorClose(t, s)
	if selftestsvc.PreflightOf(execution)(context.Background()) == nil || store.durablePlanStore.admits != 0 || journal.admits != 0 || native.calls != 0 {
		t.Fatal("closed owner accepted")
	}
}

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

func (s *computerConnector) newConnectorSelfTest(ctx context.Context, slot *connectordesktop.Slot, workspace, operation string, publication connectordomain.Publication) (*selftestsvc.Execution, error) {
	return s.selfTest(slot).Open(ctx, workspace, operation, publication)
}

func (s *computerConnector) selectSelfTest(ctx context.Context, slot *connectordesktop.Slot, workspace, operation string, publication connectordomain.Publication) (*selftestsvc.Execution, error) {
	return s.selfTest(slot).Select(ctx, workspace, operation, publication)
}

func (s *computerConnector) listConnectorSelfTestMarkers(ctx context.Context, slot *connectordesktop.Slot, workspace string) ([]computerrepo.SelfTestMarkerHistoryEntry, error) {
	return s.selfTest(slot).Markers(ctx, workspace)
}

func (s *computerConnector) listConnectorSelfTests(ctx context.Context, slot *connectordesktop.Slot, workspace string) ([]computerrepo.SelfTestHistoryEntry, error) {
	return s.selfTest(slot).History(ctx, workspace)
}

func (s *computerConnector) observeConnectorSelfTest(ctx context.Context, slot *connectordesktop.Slot, binding state.SelfTestBinding) (selftestsvc.Report, error) {
	return s.selfTest(slot).Observe(ctx, binding)
}

func connectorSelfTestSteps(connector *computerConnector, slot *connectordesktop.Slot, publication connectordomain.Publication) selftestsvc.Steps {
	return connector.selfTest(slot).Steps(publication)
}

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

func (s *SettingsMutationIngress) createSelfTestScratch(ctx context.Context, operation, workspace string, publication wire.ComputerAuthorityPublication) (*mutationsvc.OwnerResult, error) {
	return s.createSelfTestScratchForRun(ctx, nil, operation, workspace, publication)
}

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

func (s *SettingsMutationIngress) createSelfTestScratch(ctx context.Context, operation, workspace string, publication wire.ComputerAuthorityPublication) (*mutationsvc.OwnerResult, error) {
	return s.createSelfTestScratchForRun(ctx, nil, operation, workspace, publication)
}

func (s *SettingsMutationIngress) createSelfTestScratchForRun(ctx context.Context, run *selfTestRunLease, operation, workspace string, publication wire.ComputerAuthorityPublication) (*mutationsvc.OwnerResult, error) {
	return s.selfTestOwner().CreateScratch(ctx, run, operation, workspace, connectordesktop.PublicationFromWire(publication))
}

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

func (s *SettingsMutationIngress) createSelfTestScratch(ctx context.Context, operation, workspace string, publication wire.ComputerAuthorityPublication) (*mutationsvc.OwnerResult, error) {
	return s.createSelfTestScratchForRun(ctx, nil, operation, workspace, publication)
}

func (s *SettingsMutationIngress) createSelfTestScratchForRun(ctx context.Context, run *selfTestRunLease, operation, workspace string, publication wire.ComputerAuthorityPublication) (*mutationsvc.OwnerResult, error) {
	return s.selfTestOwner().CreateScratch(ctx, run, operation, workspace, connectordesktop.PublicationFromWire(publication))
}

func (s *SettingsMutationIngress) observeSelfTestScratch(ctx context.Context, operation, workspace string, generation uint64) (*mutationsvc.OwnerResult, error) {
	return s.selfTestOwner().ObserveScratch(ctx, operation, workspace, generation)
}

func (s *SettingsMutationIngress) cleanupSelfTestScratchForRun(ctx context.Context, run *selfTestRunLease, publication wire.ComputerAuthorityPublication) (*mutationsvc.ScratchCleanupResult, error) {
	return s.selfTestOwner().CleanupScratch(ctx, run, connectordesktop.PublicationFromWire(publication))
}

func (s *SettingsMutationIngress) observeSelfTestScratch(ctx context.Context, operation, workspace string, generation uint64) (*mutationsvc.OwnerResult, error) {
	return s.selfTestOwner().ObserveScratch(ctx, operation, workspace, generation)
}

func (s *SettingsMutationIngress) mutateFixture(ctx context.Context, run *selfTestRunLease, connector *computerConnector, slot *connectordesktop.Slot, operation, call string, edit bool) (*mutationct.ConnectorResponse, error) {
	return connector.selfTest(slot).MutateFixture(ctx, run, operation, call, edit)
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

func (s *SettingsMutationIngress) checkShellForRun(ctx context.Context, run *selfTestRunLease, check *selfTestShell) selftestsvc.CheckShellResult {
	return check.CheckForRun(ctx, run)
}

func (s *SettingsMutationIngress) waitSelfTestCollectors() {
	_, _ = s.selftest.JoinCollectors(context.Background(), selftestsvc.JoinCollectorsCommand{})
}

// beginSelfTestStage only reserves the gate. It does not authorize, admit or
// execute a mutation. The caller must already own the original admitted
// attempt.
func (s *SettingsMutationIngress) beginSelfTestStage(ctx context.Context, operation string) (*selftestsvc.Stage, error) {
	return s.beginSelfTestStageBound(ctx, operation, "")
}

func (s *SettingsMutationIngress) beginSelfTestStageForWorkspace(ctx context.Context, operation, workspace string) (*selftestsvc.Stage, error) {
	if workspace == "" {
		return nil, workspacect.StoreUnavailable()
	}
	return s.beginSelfTestStageBound(ctx, operation, workspace)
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

func (s *SettingsMutationIngress) waitSelfTestStage() {
	_, _ = s.selftest.WaitStage(context.Background(), selftestsvc.WaitStageCommand{})
}

func (s *SettingsMutationIngress) closeSelfTestCustody() error {
	_, err := s.selftest.CloseCustody(context.Background(), selftestsvc.CloseCustodyCommand{})
	return err
}

func (s *SettingsMutationIngress) closeSelfTestStageAdmission() {
	_, _ = s.selftest.CloseStageAdmission(context.Background(), selftestsvc.CloseStageAdmissionCommand{})
}
