package read

import (
	"testing"

	domainapproval "github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	rules "github.com/legrch/farol/apps/engine/modules/chat/domain/read"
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
		if _, err := w.service.Approve(ctx, ApproveCommand{OperationID: "approval", ID: id, PrincipalKey: "key", Seen: domainapproval.AccountObservation{PrincipalKey: "key", ObservedAtMillis: 1}}); err != rules.ErrAccount {
			t.Fatal(err)
		}
		w.heard()
	}
}

func TestNoAccountIsApprovedForAnotherPreview(t *testing.T) {
	w := newWorld(t)
	if err := w.approve(); err != rules.ErrAccount {
		t.Fatal(err)
	}
	w = previewed(t)
	if _, err := w.service.Approve(ctx, ApproveCommand{ID: "other"}); err != rules.ErrAccount {
		t.Fatal(err)
	}
	w.heard()
}
