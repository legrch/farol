package boot

import (
	"context"
	"strconv"

	"github.com/legrch/farol/modules/computer/app/port"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	state "github.com/legrch/farol/modules/computer/domain/mutation"
)

// newConnectorSelfTest selects only the current already-qualified connector.
// It performs no journal write, approval renewal, or native filesystem effect.
// The caller must retain the returned execution for its entire lifetime.
func (s *computerConnector) newConnectorSelfTest(ctx context.Context, slot *connectorSlot, workspace, operation string, publication connectordomain.Publication) (*selftestsvc.Execution, error) {
	ids, valid := selfTestIDsV4(operation)
	if s == nil || s.root == nil || s.mutations == nil || s.mutations.computer != s.root || slot == nil || slot.Attachment().guard == nil || !valid || !state.Identifier(workspace, 120) || slot.Publication() != publication {
		return nil, workspacect.StoreUnavailable()
	}
	execution := slot.Execution()
	if err := s.checkMutationSlot(ctx, slot, execution); err != nil {
		return nil, err
	}
	generation, err := strconv.ParseUint(publication.Generation, 10, 64)
	if err != nil || generation > state.MaxSafeInteger || strconv.FormatUint(generation, 10) != publication.Generation {
		return nil, mutationInvalid()
	}
	requested := connectordesktop.PublicationToWire(publication)
	if _, err := s.root.settingsAuthority(ctx, requested); err != nil {
		return nil, err
	}
	repo, ok := s.mutations.dependencies.repository.(port.SelfTestRepository)
	if !ok || repo == nil {
		return nil, workspacect.StoreUnavailable()
	}
	binding := state.SelfTestBinding{Identity: state.Identity{Scope: state.ScopeOwnerSettings, OperationID: operation, OwnerID: s.root.ownerID, ProfileID: s.root.peer.ProfileId, ComputerID: s.root.computerID}, WorkspaceID: workspace, ComputerGeneration: generation, Version: 4}
	if !binding.Valid() {
		return nil, mutationInvalid()
	}
	owner, err := s.mutations.selftest.NewPlanOwner(ctx, selftestsvc.NewPlanOwnerCommand{IDs: ids, Workspace: workspace, Steps: connectorSelfTestSteps{connector: s, slot: slot, publication: publication}})
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	preflight := func(ctx context.Context) error {
		execution := slot.Execution()
		if err := s.checkMutationSlot(ctx, slot, execution); err != nil {
			return err
		}
		_, err := s.root.settingsAuthority(ctx, requested)
		return err
	}
	out, err := s.mutations.selftest.NewExecution(ctx, selftestsvc.NewExecutionCommand{Binding: binding, Repository: repo, Preflight: preflight, Owner: owner.Owner, Version: 4, Origin: selfTestOrigin{slot: slot, publication: publication}})
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	return out.Execution, nil
}
