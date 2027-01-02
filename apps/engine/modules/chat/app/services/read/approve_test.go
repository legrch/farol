package read

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
)

func TestAnAccountIsApprovedOnce(t *testing.T) {
	for _, why := range []error{nil, no, errLost} {
		w := previewed(t)
		w.fail["approve"] = why
		for range 2 {
			if err := w.approve(); err != why {
				t.Fatal(err, why)
			}
		}
		w.heard("approve")
		// Another observation is not the one that was asked about.
		if err := w.service.ApprovePreview(ctx, ApprovePreviewCommand{
			OperationID:  "approval",
			ID:           id,
			PrincipalKey: "key",
			Seen: approval.AccountObservation{
				PrincipalKey:     "key",
				ObservedAtMillis: 1,
			},
		}); err != domain.ErrAccountUnconfirmed {
			t.Fatal(err)
		}
		w.heard()
	}
}

func TestNoAccountIsApprovedForAnotherPreview(t *testing.T) {
	w := newWorld(t)
	if err := w.approve(); err != domain.ErrAccountUnconfirmed {
		t.Fatal(err)
	}
	w = previewed(t)
	if err := w.service.ApprovePreview(ctx, ApprovePreviewCommand{ID: "other"}); err != domain.ErrAccountUnconfirmed {
		t.Fatal(err)
	}
	w.heard()
}
