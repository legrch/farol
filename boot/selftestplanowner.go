package boot

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/port"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"github.com/legrch/farol/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	selftestinfra "github.com/legrch/farol/modules/computer/infra/selftest"
	"github.com/legrch/farol/transport/desktop"
)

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

// connectorSelfTestSteps are the self-test service's steps over one
// connector slot. It wires each effect to its boot owner and classifies its
// error; the service decides every step.
type connectorSelfTestSteps struct {
	connector   *computerConnector
	slot        *connectorSlot
	publication connectordomain.Publication
}

var _ selftestsvc.Steps = connectorSelfTestSteps{}

func (s connectorSelfTestSteps) Selected() bool {
	return s.connector != nil && s.connector.mutations != nil && s.slot != nil && s.slot.Attachment().guard != nil && s.slot.Publication() == s.publication
}

func (s connectorSelfTestSteps) Routed() bool {
	return s.connector != nil && s.connector.mutations != nil && s.slot != nil && s.slot.Attachment().route != nil
}

func (s connectorSelfTestSteps) Confirm(ctx context.Context) error {
	return selftestinfra.Failure(s.connector.checkMutationSlot(ctx, s.slot, s.slot.Execution()))
}

func (connectorSelfTestSteps) Unavailable() error {
	return selftestinfra.Failure(workspacect.StoreUnavailable())
}

func (s connectorSelfTestSteps) CreateScratch(ctx context.Context, run *selftestsvc.Run, operation, workspace string) (*port.SelfTestOutcome, error) {
	out, err := s.connector.mutations.createSelfTestScratchForRun(ctx, run, operation, workspace, connectordesktop.PublicationToWire(s.publication))
	if err != nil {
		return nil, selftestinfra.Failure(err)
	}
	if out == nil {
		return nil, nil
	}
	outcome := &port.SelfTestOutcome{OperationID: out.OperationID, Phase: out.Phase, Publication: out.Publication, Receipt: out.Receipt != nil}
	if out.Failure != nil {
		outcome.FailureCode = out.Failure.Code
	}
	return outcome, nil
}

func (s connectorSelfTestSteps) Mutate(ctx context.Context, run *selftestsvc.Run, operation, call string, edit bool) (*port.SelfTestOutcome, error) {
	out, err := s.connector.mutations.mutateFixture(ctx, run, s.connector, s.slot, operation, call, edit)
	if err != nil {
		return nil, selftestinfra.Failure(err)
	}
	return connectorOutcome(out), nil
}

func (s connectorSelfTestSteps) Observe(ctx context.Context, operation, workspace, path string) (*port.SelfTestOutcome, error) {
	out, err := s.connector.observeMutation(ctx, s.slot, operation, mutationct.ConnectorObservation{WorkspaceID: workspace, RelativePath: path})
	if err != nil {
		return nil, selftestinfra.Failure(err)
	}
	return connectorOutcome(out), nil
}

func connectorOutcome(out *mutationct.ConnectorResponse) *port.SelfTestOutcome {
	if out == nil {
		return nil
	}
	outcome := &port.SelfTestOutcome{OperationID: out.OperationID, Phase: out.Phase, Publication: out.Publication, Receipt: out.Receipt != nil}
	if out.Receipt != nil {
		outcome.AfterSHA256 = out.Receipt.AfterSHA256
	}
	if out.Failure != nil {
		outcome.FailureCode = out.Failure.Code
	}
	return outcome
}

func (s connectorSelfTestSteps) Cleanup(ctx context.Context, run *selftestsvc.Run) (*port.SelfTestOutcome, error) {
	out, err := s.connector.mutations.cleanupSelfTestScratchForRun(ctx, run, connectordesktop.PublicationToWire(s.publication))
	if err != nil {
		return nil, selftestinfra.Failure(err)
	}
	if out == nil {
		return nil, nil
	}
	outcome := &port.SelfTestOutcome{Phase: out.Phase, Publication: out.Publication}
	if out.Failure != nil {
		outcome.FailureCode = out.Failure.Code
	}
	return outcome, nil
}

func (s connectorSelfTestSteps) Shell(kind selftestsvc.ShellKind, workspace, operation, call, cancelOperation string) (selftestsvc.ShellProcess, error) {
	check, err := newSelfTestShell(s.connector, s.slot, workspace, operation, call, cancelOperation, kind)
	if err != nil {
		return nil, err
	}
	if check.owner.mutations == nil {
		return nil, workspacect.StoreUnavailable()
	}
	return selfTestShellProcess{check}, nil
}

// workspace is the slot's workspace checks over its route as it is now.
func (s connectorSelfTestSteps) workspace() selftestinfra.Workspace {
	route := s.slot.Attachment().route
	return selftestinfra.Workspace{Execution: s.slot.Execution, Native: route.workspace,
		Select: func(ctx context.Context, workspace port.Workspace, binding port.TaskBinding, kind authority.Capability, catalogue bool) (*workspacect.Contract, error) {
			selected := *s.slot.Attachment().route
			selected.workspace = workspace
			if catalogue {
				return selected.selectCatalogueContract(ctx, binding)
			}
			return selected.selectContract(ctx, binding, kind)
		}}
}

func (s connectorSelfTestSteps) Bound(kind port.SelfTestCheckKind) bool {
	return s.workspace().Bound(kind)
}

func (s connectorSelfTestSteps) Check(ctx context.Context, request port.SelfTestCheckRequest) (*port.SelfTestCheck, error) {
	return s.workspace().Check(ctx, request)
}
