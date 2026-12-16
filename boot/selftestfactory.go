package boot

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/port"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/transport/desktop"
)

// newConnectorSelfTest selects only the current already-qualified connector.
// It performs no journal write, approval renewal, or native filesystem effect.
// The caller must retain the returned execution for its entire lifetime.
func (s *computerConnector) newConnectorSelfTest(ctx context.Context, slot *connectorSlot, workspace, operation string, publication connectordomain.Publication) (*selftestsvc.Execution, error) {
	if s == nil || s.root == nil || s.mutations == nil {
		return nil, workspacect.StoreUnavailable()
	}
	out, err := s.mutations.selftest.OpenExecution(ctx, s.selfTestOpening(slot, workspace, operation, publication))
	if err != nil {
		return nil, err
	}
	return out.Execution, nil
}

// selfTestOpening wires one selection to slot as it is now: its live check,
// the requested publication's settings authority, the repository and the
// slot's steps.
func (s *computerConnector) selfTestOpening(slot *connectorSlot, workspace, operation string, publication connectordomain.Publication) selftestsvc.OpenExecutionCommand {
	requested := connectordesktop.PublicationToWire(publication)
	repo, _ := s.mutations.dependencies.repository.(port.SelfTestRepository)
	return selftestsvc.OpenExecutionCommand{OperationID: operation, Workspace: workspace, Generation: publication.Generation,
		Ready: s.mutations.computer == s.root && slot != nil && slot.Attachment().guard != nil && slot.Publication() == publication,
		Owner: selftestsvc.Owner{OwnerID: s.root.ownerID, ProfileID: s.root.peer.ProfileId, ComputerID: s.root.computerID}, Valid: desktop.ValidID,
		Confirm: func(ctx context.Context) error { return s.checkMutationSlot(ctx, slot, slot.Execution()) },
		Authority: func(ctx context.Context) error {
			_, err := s.root.settingsAuthority(ctx, requested)
			return err
		},
		Repository: repo, Steps: connectorSelfTestSteps{connector: s, slot: slot, publication: publication},
		Origin: selfTestOrigin{slot: slot, publication: publication}, Invalid: mutationInvalid, Unavailable: workspacect.StoreUnavailable}
}
