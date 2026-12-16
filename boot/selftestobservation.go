package boot

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/port"
	mutationsvc "github.com/legrch/farol/modules/computer/app/services/mutation"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	state "github.com/legrch/farol/modules/computer/domain/mutation"
)

// listConnectorSelfTestMarkers wires the self-test service's marker history
// to the repository and the slot's read lease.
func (s *computerConnector) listConnectorSelfTestMarkers(ctx context.Context, slot *connectorSlot, workspace string) ([]port.SelfTestMarkerHistoryEntry, error) {
	if s == nil || s.root == nil || s.mutations == nil || s.mutations.computer != s.root || slot == nil {
		return nil, mutationInvalid()
	}
	repo, _ := s.mutations.dependencies.repository.(port.SelfTestMarkerHistoryRepository)
	out, err := s.mutations.selftest.ListMarkers(ctx, selftestsvc.ListMarkersQuery{Workspace: workspace, Repository: repo, Access: s.selfTestHistory(slot)})
	if err != nil {
		return nil, err
	}
	return out.Entries, nil
}

// listConnectorSelfTests wires the self-test service's history to the
// repository and the slot's read lease.
func (s *computerConnector) listConnectorSelfTests(ctx context.Context, slot *connectorSlot, workspace string) ([]port.SelfTestHistoryEntry, error) {
	if s == nil || s.root == nil || s.mutations == nil || s.mutations.computer != s.root || slot == nil {
		return nil, mutationInvalid()
	}
	repo, _ := s.mutations.dependencies.repository.(port.SelfTestHistoryRepository)
	out, err := s.mutations.selftest.ListHistory(ctx, selftestsvc.ListHistoryQuery{Workspace: workspace, Repository: repo, Access: s.selfTestHistory(slot)})
	if err != nil {
		return nil, err
	}
	return out.Entries, nil
}

// observeConnectorSelfTest wires the self-test service's parent observation
// to the repository and the slot's read lease.
func (s *computerConnector) observeConnectorSelfTest(ctx context.Context, slot *connectorSlot, binding state.SelfTestBinding) (selftestsvc.Report, error) {
	if s == nil || s.root == nil || s.mutations == nil || s.mutations.computer != s.root || slot == nil {
		return selftestsvc.Report{Status: "unknown"}, mutationInvalid()
	}
	repo, _ := s.mutations.dependencies.repository.(port.SelfTestRepository)
	out, err := s.mutations.selftest.ObserveParent(ctx, selftestsvc.ObserveParentQuery{Binding: binding, Repository: repo, Access: s.selfTestHistory(slot)})
	return out.Report, err
}

// selfTestHistory is the self-test observations' access over slot: the
// slot as it is now, its read lease, and the root's owner.
func (s *computerConnector) selfTestHistory(slot *connectorSlot) selftestsvc.HistoryAccess {
	return selftestsvc.HistoryAccess{Owner: selftestsvc.Owner{OwnerID: s.root.ownerID, ProfileID: s.root.peer.ProfileId, ComputerID: s.root.computerID},
		Confirm: func(ctx context.Context) error { return s.checkMutationSlot(ctx, slot, slot.Execution()) },
		Guard: func(ctx context.Context) (selftestsvc.Disclosure, error) {
			out, err := s.mutationConnector().Observation(ctx, mutationsvc.ObservationQuery{Slot: s.processSlot(slot)})
			if err != nil {
				return nil, err
			}
			return out.Observation.WithMutationObservation, nil
		},
		Invalid: mutationInvalid, Unavailable: workspacect.StoreUnavailable}
}
