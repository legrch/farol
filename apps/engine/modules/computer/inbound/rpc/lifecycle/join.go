package lifecycle

import (
	"context"

	lifecyclesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	"github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var joining = invocation.Call[wire.ComputerMemberJoin, *computer.MemberJoinResponse]{
	Response: "Empty",
	Ended:    ended[wire.ComputerMemberJoin],
}

// Join is the first call of a connection, with the digest of the launch file it
// serves.
func (s *Server) Join(ctx context.Context, in *computer.MemberJoin) (*computer.MemberJoinResponse, error) {
	if err := s.member.AdmitMember(ctx, lifecyclesvc.AdmitMemberCommand{Digest: in.GetDigest()}); err != nil {
		return nil, err
	}
	return &computer.MemberJoinResponse{}, nil
}
