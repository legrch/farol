package boot

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/port"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	"github.com/legrch/farol/modules/computer/app/services/session"
	selftestdesktop "github.com/legrch/farol/modules/computer/desktop/selftest"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	state "github.com/legrch/farol/modules/computer/domain/mutation"
	"github.com/legrch/farol/transport/desktop"
)

// selfTestMethods wires the self-test desktop adapter to the session's
// current slot and this root's self-test owners.
func (s *computerConnector) selfTestMethods() map[string]desktop.Method {
	return selftestdesktop.SelfTest{Slot: func(ctx context.Context) (*selftestdesktop.Slot, error) {
		out, err := s.session.SelfTestSlot(ctx, session.SelfTestSlotQuery{})
		if err != nil {
			return nil, err
		}
		// The session service only ever hands out its own slots.
		return s.selfTestSlot(out.Slot.(*connectorSlot)), nil
	}}.Methods()
}

// selfTestSlot is the self-test operations of slot.
func (s *computerConnector) selfTestSlot(slot *connectorSlot) *selftestdesktop.Slot {
	return &selftestdesktop.Slot{
		Markers: func(ctx context.Context, workspace string) ([]port.SelfTestMarkerHistoryEntry, error) {
			return s.listConnectorSelfTestMarkers(ctx, slot, workspace)
		},
		History: func(ctx context.Context, workspace string) ([]port.SelfTestHistoryEntry, error) {
			return s.listConnectorSelfTests(ctx, slot, workspace)
		},
		Select: func(ctx context.Context, workspace, operation string, publication connectordomain.Publication) (*selftestsvc.Execution, error) {
			return s.selectSelfTest(ctx, slot, workspace, operation, publication)
		},
		Reserved: func(workspace, operation string, publication connectordomain.Publication) (*selftestsvc.Execution, error) {
			return s.reservedSelfTest(slot, workspace, operation, publication)
		},
		Observe: func(ctx context.Context, binding state.SelfTestBinding) (selftestsvc.Report, error) {
			return s.observeConnectorSelfTest(ctx, slot, binding)
		},
		MarkerRepository: func() port.SelfTestMarkerRepository {
			repo, _ := s.mutations.dependencies.repository.(port.SelfTestMarkerRepository)
			return repo
		},
		Owner: func() selftestsvc.Owner {
			return selftestsvc.Owner{OwnerID: s.root.ownerID, ProfileID: s.root.peer.ProfileId, ComputerID: s.root.computerID}
		},
	}
}
