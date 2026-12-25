package update

import (
	"context"
	"errors"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// taken is one effect the desktop holds.
type taken struct {
	id   uint64
	kind rules.EffectKind
}

// slot is where a taken effect is remembered. The rules keep at most one
// preference write, one acknowledgement and one other effect outstanding, so
// three hold everything that can still be answered.
func slot(kind rules.EffectKind) int {
	switch kind {
	case rules.WriteAutomatic, rules.WriteQuitPreference:
		return 0
	case rules.MarkSeen:
		return 1
	}
	return 2
}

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
		if !a.awaitOpen(bounded) {
			return notOpen()
		}
		result, err := a.current().Next(bounded, owner.NextCommand{})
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

// awaitOpen reports whether open built the service before ctx ended. A built
// one is seen even when ctx has ended as well.
func (a *Adapter) awaitOpen(ctx context.Context) bool {
	select {
	case <-a.opened:
	case <-ctx.Done():
	}
	return a.current() != nil
}

// hand puts one taken effect on the wire and remembers what may answer it. An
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
	if effect.ID != 0 {
		a.taken[slot(effect.Kind)] = taken{effect.ID, effect.Kind}
	}
	a.carried[request] = struct{}{}
	return outcome, nil
}

// kindOf is the kind of a taken effect.
func (a *Adapter) kindOf(id uint64) (rules.EffectKind, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, held := range a.taken {
		if id != 0 && held.id == id {
			return held.kind, true
		}
	}
	return "", false
}

// forget drops an effect that can no longer be answered.
func (a *Adapter) forget(id uint64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for index := range a.taken {
		if a.taken[index].id == id {
			a.taken[index] = taken{}
		}
	}
}
