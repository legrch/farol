package authority

import (
	"context"

	authoritysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var releasing = invocation.Call[wire.ComputerAuthorityRelease, *computerv1.AuthorityReleased]{
	Response: "ComputerAuthorityReleased",
}

// ReleaseAuthority gives a hold of this connection back.
func (s *Server) ReleaseAuthority(ctx context.Context, in *computerv1.AuthorityRelease) (*computerv1.AuthorityReleased, error) {
	if err := s.reservations.ReleaseHold(ctx, authoritysvc.ReleaseHoldCommand{
		ID:         in.GetId(),
		Connection: invocation.Connection(ctx),
	}); err != nil {
		return nil, err
	}
	return &computerv1.AuthorityReleased{Status: "done"}, nil
}
