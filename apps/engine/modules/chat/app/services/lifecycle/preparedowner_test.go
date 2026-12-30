package lifecycle

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// A consumer that never confirms its promotion leaves it outside the queue, so
// every preparation belongs to the conversation that was queued for it, whether
// that was before or after the unconfirmed promotion.
func TestReadIntentUnconfirmedPromotionNeverTakesAnotherPreparation(t *testing.T) {
	s, b, j, _ := conversationOwner(t)
	ctx := context.Background()
	h := admit(t, s, "1")
	earlier, err := createOn(s, ctx, input("2"))
	if err != nil {
		t.Fatal(err)
	}
	writes := j.count()
	staged, err := stageConversation(ctx, s, h, input("1"), sendPermitted)
	if err != nil || j.count() != writes {
		t.Fatal("stage wrote", err)
	}
	later, err := createOn(s, ctx, input("3"))
	if err != nil {
		t.Fatal(err)
	}
	for n, own := range []*Conversation{earlier, later} {
		prepared, err := prepareOn(s, ctx, 100)
		if err != nil || prepared.Lease.Identity.OperationID != own.handle.fixed.OperationID || int(prepared.Lease.SlotOrdinal) != n+1 {
			t.Fatal("preparation taken by another turn", n, prepared, err)
		}
		if named, err := ownerOn(s, ctx, *prepared); err != nil || named != own.handle.fixed {
			t.Fatal(named, err)
		}
	}
	if _, err := prepareOn(s, ctx, 100); !errors.Is(err, turn.NotFound) {
		t.Fatal("an unconfirmed turn was reserved", err)
	}
	view, err := s.queue.Snapshot(h.fixed.Identity())
	if err != nil || view.Phase != turn.Admitted || view.Reserved || view.HasResult {
		t.Fatal(view, err)
	}
	if err := staged.Send(ctx, 100); !errors.Is(err, turn.Transition) || len(b.sent) != 0 || len(b.prepares) != 2 {
		t.Fatal("staged turn sent", err, b.sent)
	}
}
