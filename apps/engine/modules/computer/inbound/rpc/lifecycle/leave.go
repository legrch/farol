package lifecycle

import (
	"context"

	lifecyclesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	"github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var leaving = invocation.Call[wire.ComputerMemberLeave, *computer.MemberLeaveResponse]{
	Response: "Empty",
	Ended:    ended[wire.ComputerMemberLeave],
}

// Leave is the last call of a member.
func (s *Server) Leave(ctx context.Context, in *computer.MemberLeave) (*computer.MemberLeaveResponse, error) {
	if err := s.member.DepartMember(ctx, lifecyclesvc.DepartMemberCommand{EffectsUnresolved: in.GetEffectsUnresolved()}); err != nil {
		return nil, err
	}
	return &computer.MemberLeaveResponse{}, nil
}
