package turn

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/exchange"
	"github.com/legrch/farol/transport/desktop"
)

func (s *Ingress) serveSend(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
	return s.serveAction(ctx, r, Handle.Send)
}

// Send sends the message of one retained turn, with the check it was retained
// with ahead of it.
func (s *Ingress) Send(ctx context.Context, handle string, deadline uint64) error {
	h, err := s.Get(handle)
	if err != nil {
		return err
	}
	return h.Send(ctx, deadline)
}

func (s *Ingress) serveObserve(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
	return s.serveAction(ctx, r, func(h Handle, ctx context.Context, deadline uint64) error {
		// A busy observation took nothing that is not written and its event is
		// served again. The caller is answered like one that found no news and
		// asks again at its own pace; a refusal would end its response.
		err := h.Conversation.Observe(ctx, deadline)
		if busy(err) {
			return nil
		}
		return err
	})
}

// One deadline-bounded browser step on a retained handle.
func (s *Ingress) serveAction(ctx context.Context, r desktop.Request, step func(Handle, context.Context, uint64) error) (*desktop.Outcome, error) {
	var in wire.ChatAction
	if r.OperationID == "" || desktop.DecodeBody(r, "ChatAction", &in) != nil {
		return desktop.InvalidRequest()
	}
	h, e := s.Get(in.HandleId)
	if e != nil {
		return desktop.InvalidRequest()
	}
	if _, e := exchange.Deadline(desktop.Uint(in.DeadlineMillis)); e != nil {
		return desktop.InvalidRequest()
	}
	e = step(h, ctx, desktop.Uint(in.DeadlineMillis))
	return desktop.ShapedResult("Empty", wire.Empty{}, e)
}
