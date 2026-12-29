package delegation

import (
	"context"

	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var observing = invocation.Call[wire.TaskRoutedRequest, *taskv1.DelegationStatus]{
	Request: "TaskRoutedRequest", Response: "TaskStatus", Ended: ended[wire.TaskRoutedRequest],
}

// Observe asks the provider where the task stands. It is a read: it cannot issue a
// new provider turn. The selected owner may retain what it saw, and an unknown
// never becomes a dispatch.
func (s *Server) Observe(ctx context.Context, in *taskv1.DelegationRouted) (*taskv1.DelegationStatus, error) {
	turn, err := s.turns.turn(ctx, in.GetHandleId())
	if err != nil {
		return nil, err
	}
	found, err := turn.Observe(ctx)
	if err != nil {
		return nil, err
	}
	return status(found), nil
}

// Observe explicitly polls only the current selected Task. Exact dispatch reads
// never call this method, poll a provider or settle an unknown mutation.
func (g *Ingress) Observe(ctx context.Context) (*controlct.StatusResponse, error) {
	return enter(ctx, g, activeTurn, func() (*controlct.StatusResponse, error) {
		out, err := g.control.Status(ctx, controlct.TaskRequest{TaskID: g.scope.TaskID})
		if err != nil {
			return nil, err
		}
		if out.TaskID != g.scope.TaskID || out.Binding != g.binding {
			return nil, &Failure{Code: "TASK_IDENTITY_MISMATCH"}
		}
		// A known terminal observation may close this admission. A different active
		// turn is never returned as if it belonged to this selected facade.
		if err := g.selectedAdmission(ctx, false); err != nil {
			return nil, err
		}
		return out, nil
	})
}
