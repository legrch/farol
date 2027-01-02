package session

import (
	"context"

	sessionsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

var closing = invocation.Call[wire.CoreFreshClose, *chatv1.SessionClosed]{
	Response: "CoreFreshClosed",
}

// Close drains the session of an admitted request.
func (s *Server) Close(ctx context.Context, _ *chatv1.SessionCloseRequest) (*chatv1.SessionClosed, error) {
	if err := s.owner.CloseSession(ctx, sessionsvc.CloseSessionCommand{}); err != nil {
		return nil, err
	}
	return &chatv1.SessionClosed{Drained: true}, nil
}

// drained serves the close. It runs beside the other calls: the drain waits for
// owners that still need replies from the desktop. A request without an
// operation ID or with a body that the wire does not admit is not answered as
// an invalid one: the owner is told that it is malformed and refuses it by its
// own rule.
func drained(owner Owner) invocation.Served {
	return closing.Effect(refusal).Invalid(func(ctx context.Context, _ envelope.Request) (*envelope.Outcome, error) {
		err := owner.CloseSession(ctx, sessionsvc.CloseSessionCommand{Malformed: true})
		return refusal(err)
	}).Beside()
}
