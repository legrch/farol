package delegation

import (
	"context"

	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var resolving = invocation.Call[wire.TaskRoutedRequest, *taskv1.DelegationResolution]{
	Request: "TaskRoutedRequest", Response: "TaskResolution", Ended: ended[wire.TaskRoutedRequest],
}

// Resolve answers what the turn is bound to.
func (s *Server) Resolve(ctx context.Context, in *taskv1.DelegationRouted) (*taskv1.DelegationResolution, error) {
	turn, err := s.turns.turn(ctx, in.GetHandleId())
	if err != nil {
		return nil, err
	}
	found, err := turn.Resolve(ctx)
	if err != nil {
		return nil, err
	}
	return resolution(found), nil
}

func (g *Ingress) Resolve(ctx context.Context) (*controlct.ResolveResponse, error) {
	return enter(ctx, g, selectedTurn, func() (*controlct.ResolveResponse, error) {
		out, err := g.control.Resolve(ctx, controlct.ResolveRequest{Selection: g.selection})
		if err != nil {
			return nil, err
		}
		if out.Binding != g.binding {
			return nil, &Failure{Code: "TASK_IDENTITY_MISMATCH"}
		}
		return out, nil
	})
}
