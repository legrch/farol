package lifecycle

import (
	"context"

	"github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var observing = invocation.Call[wire.Empty, *computer.MemberState]{
	Response: "ComputerMemberState",
	Ended:    ended[wire.Empty],
}

// Observe is the waiting read by which a Stop reaches the member.
func (s *Server) Observe(ctx context.Context, _ *computer.MemberObserveRequest) (*computer.MemberState, error) {
	now, err := s.member.WatchStop(ctx)
	if err != nil {
		return nil, err
	}
	return &computer.MemberState{Stopping: now.Stopping}, nil
}
