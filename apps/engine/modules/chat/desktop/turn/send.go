package turn

import (
	"context"

	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/exchange"
)

// Send sends the message of one retained turn, with the check it was retained
// with ahead of it.
func (s *Ingress) Send(ctx context.Context, handle string, deadline uint64) error {
	_, err := s.turns.Send(ctx, turnsvc.SendCommand{Handle: handle, DeadlineMillis: deadline})
	return err
}

func (s *Ingress) serveObserve(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var in wire.ChatAction
	if r.OperationID == "" || envelope.DecodeBody(r, "ChatAction", &in) != nil {
		return envelope.InvalidRequest()
	}
	deadline := envelope.Uint(in.DeadlineMillis)
	if _, err := exchange.Deadline(deadline); err != nil {
		return envelope.InvalidRequest()
	}
	_, err := s.turns.Observe(ctx, turnsvc.ObserveCommand{Handle: in.HandleId, DeadlineMillis: deadline})
	return outcome("Empty", wire.Empty{}, err)
}
