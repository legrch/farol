package lifecycle

import (
	"context"

	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var leaving = invocation.Call[wire.ComputerMemberLeave, *computerv1.MemberLeaveResponse]{
	Request: "ComputerMemberLeave", Response: "Empty", Ended: ended[wire.ComputerMemberLeave],
}

// Leave is the last call of a member.
func (s *Server) Leave(ctx context.Context, in *computerv1.MemberLeave) (*computerv1.MemberLeaveResponse, error) {
	if _, err := s.membership.Depart(ctx, app.DepartCommand{EffectsUnresolved: in.GetEffectsUnresolved()}); err != nil {
		return nil, err
	}
	return &computerv1.MemberLeaveResponse{}, nil
}
