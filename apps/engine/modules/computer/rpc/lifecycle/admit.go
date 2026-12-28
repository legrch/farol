package lifecycle

import (
	"context"

	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var joining = invocation.Call[wire.ComputerMemberJoin, *computerv1.MemberJoinResponse]{
	Request: "ComputerMemberJoin", Response: "Empty", Ended: ended[wire.ComputerMemberJoin],
}

// Join is the first call of a connection, with the digest of the launch file it
// serves.
func (s *Server) Join(ctx context.Context, in *computerv1.MemberJoin) (*computerv1.MemberJoinResponse, error) {
	if _, err := s.membership.Admit(ctx, app.AdmitCommand{Digest: in.GetDigest()}); err != nil {
		return nil, err
	}
	return &computerv1.MemberJoinResponse{}, nil
}
