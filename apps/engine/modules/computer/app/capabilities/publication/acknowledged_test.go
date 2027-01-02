package publication

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/tests/support/refusal"
)

func TestPublishedIsOnlyTheRecordInForceAtTheGeneration(t *testing.T) {
	ctx := context.Background()
	out, err := newLeasing(t).svc.Acknowledged(ctx, 3)
	if err != nil || out != leasePublication {
		t.Fatal(out, err)
	}
	dead, cancel := context.WithCancel(ctx)
	cancel()
	for name, change := range map[string]func(*leasing) (context.Context, uint64){
		"another generation": func(*leasing) (context.Context, uint64) { return ctx, 4 },
		"withdrawing":        func(h *leasing) (context.Context, uint64) { h.svc.bar(); return ctx, 3 },
		"withdrawn": func(h *leasing) (context.Context, uint64) {
			if _, err := h.svc.Withdraw(); err != nil {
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
		out, err := h.svc.Acknowledged(asked, generation)
		var unpublished *domain.PublicationRefusal
		var uncertain *domain.PublicationUncertain
		if out != (identity.Publication{}) || !refusal.Is(err, workspace.Unavailable()) || errors.As(err, &unpublished) == (name == "unknown") ||
			errors.As(err, &uncertain) != (name == "unknown") || h.ownerReads != 0 {
			t.Error(name, out, err)
		}
	}
}
