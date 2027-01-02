package read

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

func TestADiscardTakesTheIntentBackBeforeTheTask(t *testing.T) {
	w := previewed(t)
	if out, err := w.service.DiscardPreview(ctx, DiscardPreviewCommand{ID: id}); err != nil || *out != (DiscardPreviewResult{
		ID:   id,
		Next: "discarded",
	}) {
		t.Fatal(err)
	}
	w.heard("withdraw", "forget")
	// One that is no longer held withdraws nothing.
	if out, err := w.service.DiscardPreview(ctx, DiscardPreviewCommand{ID: id}); err != nil || *out != (DiscardPreviewResult{
		ID:   id,
		Next: "discarded",
	}) {
		t.Fatal(err)
	}
	w.heard("forget")
}

func TestAWithdrawalThatFailedIsAskedAgainUntilItIsKnown(t *testing.T) {
	w := previewed(t)
	w.fail["withdraw"] = errLost
	for range 2 {
		if out, err := w.service.DiscardPreview(ctx, DiscardPreviewCommand{ID: id}); err != nil || *out != (DiscardPreviewResult{
			ID:   id,
			Next: "again",
			Code: domain.ErrReadReview.Code(),
		}) {
			t.Fatal(out, err)
		}
	}
	w.heard("withdraw", "withdraw")
	delete(w.fail, "withdraw")
	if out, err := w.service.DiscardPreview(ctx, DiscardPreviewCommand{ID: id}); err != nil || *out != (DiscardPreviewResult{
		ID:   id,
		Next: "discarded",
	}) {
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
	if out, err := w.service.DiscardPreview(ctx, DiscardPreviewCommand{ID: id}); err != nil || *out != (DiscardPreviewResult{
		ID:   id,
		Next: "discarded",
	}) {
		t.Fatal(err)
	}
	w.said = nil
	if _, err := w.prepare(); err != nil {
		t.Fatal(err)
	}
}
