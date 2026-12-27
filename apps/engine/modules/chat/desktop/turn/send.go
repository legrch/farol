package turn

import (
	"context"

	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/exchange"
)

// Send sends the message of one retained turn, with the check it was retained
// with ahead of it.
func (s *Ingress) Send(ctx context.Context, handle string, deadline uint64) error {
	h, err := s.Get(handle)
	if err != nil {
		return err
	}
	return h.Send(ctx, deadline)
}

func (s *Ingress) serveObserve(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	return s.serveAction(ctx, r, func(h Handle, ctx context.Context, deadline uint64) error {
		// A busy observation took nothing that is not written and its event is
		// served again. The caller is answered like one that found no news and
		// asks again at its own pace; a refusal would end its response.
		// The end of the pipe cuts the read itself; what was read is written.
		err := h.Conversation.Observe(context.WithoutCancel(ctx), deadline)
		if busy(err) {
			return nil
		}
		// No browser was asked to read: a clean refusal.
		if unavailable(err) {
			return refusal(conversation.UnavailableCode)
		}
		return err
	})
}

// One deadline-bounded browser step on a retained handle.
func (s *Ingress) serveAction(ctx context.Context, r envelope.Request, step func(Handle, context.Context, uint64) error) (*envelope.Outcome, error) {
	var in wire.ChatAction
	if r.OperationID == "" || envelope.DecodeBody(r, "ChatAction", &in) != nil {
		return envelope.InvalidRequest()
	}
	h, e := s.Get(in.HandleId)
	if e != nil {
		return envelope.InvalidRequest()
	}
	if _, e := exchange.Deadline(envelope.Uint(in.DeadlineMillis)); e != nil {
		return envelope.InvalidRequest()
	}
	e = step(h, ctx, envelope.Uint(in.DeadlineMillis))
	return outcome("Empty", wire.Empty{}, e)
}
