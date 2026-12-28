package lifecycle

import (
	"context"

	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var observing = invocation.Call[wire.Empty, *computerv1.MemberState]{
	Request: "Empty", Response: "ComputerMemberState", Ended: ended[wire.Empty],
}

// Observe is the waiting read by which a Stop reaches the member.
func (s *Server) Observe(ctx context.Context, _ *computerv1.MemberObserveRequest) (*computerv1.MemberState, error) {
	now, err := s.membership.Watch(ctx, app.WatchQuery{})
	if err != nil {
		return nil, err
	}
	return &computerv1.MemberState{Stopping: now.Stopping}, nil
}
