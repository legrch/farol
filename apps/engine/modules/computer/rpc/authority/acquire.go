package authority

import (
	"context"
	"errors"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var holding = invocation.Call[wire.ComputerAuthorityHold, *computerv1.AuthorityHeld]{
	Request: "ComputerAuthorityHold", Response: "ComputerAuthorityHeld", Ended: ended[wire.ComputerAuthorityHold],
}

// HoldAuthority takes the reservation of the authority for an update, or the
// connector's slot for a check.
func (s *Server) HoldAuthority(ctx context.Context, in *computerv1.AuthorityHold) (*computerv1.AuthorityHeld, error) {
	connection := invocation.Connection(ctx)
	result, err := s.authority.Acquire(ctx, service.AcquireCommand{Update: in.GetKind() == "update", Connection: connection})
	if err != nil {
		return nil, err
	}
	state, err := s.shown(ctx)
	if err != nil {
		if result.ID == "" {
			return nil, err
		}
		// Nobody learns the name of this hold, so nobody but this call can give it
		// back before the connection ends.
		_, lost := s.authority.Release(context.WithoutCancel(ctx), service.ReleaseCommand{ID: result.ID, Connection: connection})
		return nil, errors.Join(err, lost)
	}
	return &computerv1.AuthorityHeld{Status: statuses[result.Status], Code: optional(result.Code), Id: optional(result.ID),
		HeldBy: optional(string(result.HeldBy)), Running: optional(string(result.Running)), HandedOff: optional(result.HandedOff), State: state}, nil
}
