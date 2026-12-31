package publication

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
)

func TestPublishedIsOnlyTheRecordInForceAtTheGeneration(t *testing.T) {
	ctx := context.Background()
	out, err := newLeasing(t).svc.Published(ctx, PublishedQuery{Generation: 3})
	if err != nil || out.Publication != leasePublication {
		t.Fatal(out, err)
	}
	// A start asks it by the generation alone.
	if found, err := Borrow(newLeasing(t).svc).Acknowledged(ctx, 3); err != nil || found != leasePublication {
		t.Fatal(found, err)
	}
	dead, cancel := context.WithCancel(ctx)
	cancel()
	for name, change := range map[string]func(*leasing) (context.Context, uint64){
		"another generation": func(*leasing) (context.Context, uint64) { return ctx, 4 },
		"withdrawing":        func(h *leasing) (context.Context, uint64) { h.svc.bar(); return ctx, 3 },
		"withdrawn": func(h *leasing) (context.Context, uint64) {
			if _, err := h.svc.Withdraw(ctx, WithdrawCommand{}); err != nil {
				t.Fatal(err)
			}
			return ctx, 3
		},
		"no record": func(h *leasing) (context.Context, uint64) { h.svc.known = nil; return ctx, 3 },
		"exhausted": func(h *leasing) (context.Context, uint64) { h.svc.activation.Exhausted = true; return ctx, 3 },
		"unknown":   func(h *leasing) (context.Context, uint64) { h.svc.unknown = true; return ctx, 3 },
		"ended":     func(*leasing) (context.Context, uint64) { return dead, 3 },
		"no context": func(*leasing) (context.Context, uint64) {
			return nil, 3
		},
	} {
		h := newLeasing(t)
		asked, generation := change(h)
		out, err := h.svc.Published(asked, PublishedQuery{Generation: generation})
		var refusal *rules.Refusal
		var uncertain *rules.Uncertain
		if out != nil || !errors.Is(err, errUnavailable) || errors.As(err, &refusal) == (name == "unknown") ||
			errors.As(err, &uncertain) != (name == "unknown") || h.ownerReads != 0 {
			t.Error(name, out, err)
		}
		found, asOne := Borrow(h.svc).Acknowledged(asked, generation)
		if found != (wire.Publication{}) || asOne == nil || asOne.Error() != err.Error() || h.ownerReads != 0 {
			t.Error(name, found, asOne)
		}
	}
}
