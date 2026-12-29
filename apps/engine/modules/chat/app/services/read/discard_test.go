package read

import (
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/chat/domain/read"
)

func TestADiscardTakesTheIntentBackBeforeTheTask(t *testing.T) {
	w := previewed(t)
	if _, err := w.service.Discard(ctx, DiscardCommand{ID: id}); err != nil {
		t.Fatal(err)
	}
	w.heard("withdraw", "forget")
	// One that is no longer held withdraws nothing.
	if _, err := w.service.Discard(ctx, DiscardCommand{ID: id}); err != nil {
		t.Fatal(err)
	}
	w.heard("forget")
}

func TestAWithdrawalThatFailedIsAskedAgainUntilItIsKnown(t *testing.T) {
	w := previewed(t)
	w.fail["withdraw"] = errLost
	for range 2 {
		if _, err := w.service.Discard(ctx, DiscardCommand{ID: id}); err != rules.ErrReview {
			t.Fatal(err)
		}
	}
	w.heard("withdraw", "withdraw")
	delete(w.fail, "withdraw")
	if _, err := w.service.Discard(ctx, DiscardCommand{ID: id}); err != nil {
		t.Fatal(err)
	}
	w.heard("withdraw", "forget")
	if _, err := w.prepare(); err != nil {
		t.Fatal(err)
	}
}

func TestATaskThatWasNotForgottenIsStillDiscarded(t *testing.T) {
	w := previewed(t)
	w.fail["forget"] = errLost
	if _, err := w.service.Discard(ctx, DiscardCommand{ID: id}); err != nil {
		t.Fatal(err)
	}
	w.said = nil
	if _, err := w.prepare(); err != nil {
		t.Fatal(err)
	}
}
