package update

import (
	"context"
	"errors"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// next hands the one consumer the oldest effect, at most once, or nothing by
// its deadline. The desktop sends it beside open, which runs on a goroutine of
// its own, so it waits for open and is refused only when none came in time.
func (a *Adapter) next() envelope.Method {
	return envelope.Method{Concurrent: true, AfterReply: a.replied, Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var body wire.ReleaseUpdateNext
		if !envelope.DecodeRead(r, "ReleaseUpdateNext", &body) {
			return envelope.InvalidRequest()
		}
		bounded, cancel, ok := bound(ctx, r)
		if !ok {
			return envelope.InvalidRequest()
		}
		defer cancel()
		result, err := a.lifetime.Next(bounded, owner.NextCommand{})
		switch {
		// Nothing was taken.
		case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
			return envelope.ShapedResult("ReleaseUpdateNextResult", wire.ReleaseUpdateNextResult{}, nil)
		case err != nil:
			return failed(err)
		}
		return a.hand(r.RequestID, result.Effect)
	}}
}

// hand puts one taken effect on the wire. An
// effect that cannot be put there is never handed out again, so the channel is
// over.
func (a *Adapter) hand(request string, effect rules.Effect) (*envelope.Outcome, error) {
	sent := outgoing(effect)
	outcome, err := envelope.ShapedResult("ReleaseUpdateNextResult", wire.ReleaseUpdateNextResult{Effect: &sent}, nil)
	if err != nil {
		a.lose()
		return failed(owner.ErrUnavailable)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.carried[request] = struct{}{}
	return outcome, nil
}
