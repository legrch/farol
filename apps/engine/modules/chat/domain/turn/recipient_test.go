package turn

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

func TestOnlyThePreparedRecipientCanSpendTheSend(t *testing.T) {
	const preview = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90"
	owner := identity("one")
	owner.OperationID = preview
	later := owner
	later.Generation++
	for _, to := range []Recipient{Human(preview), Run(owner)} {
		q, err := Prepare(to)
		if err != nil || q.OperationID() != preview || q.Sent() {
			t.Fatal(q, err)
		}
		for _, other := range []Recipient{Human(preview), Run(owner), Run(later), Human("7c2e9d14-8b5f-4a36-a0d7-13f4c9e82b6a")} {
			if other != to {
				if after, err := q.Dispatch(other); err != domain.ErrTurnCorrelation || after != q {
					t.Fatal("changed recipient", after, err)
				}
			}
		}
		sent, err := q.Dispatch(to)
		if err != nil || !sent.Sent() || sent.Recipient() != to || q.Sent() {
			t.Fatal(sent, err)
		}
		if again, err := sent.Dispatch(to); err != domain.ErrTurnTransition || again != sent {
			t.Fatal(again, err)
		}
	}
}

func TestAnUnpreparedQuestionCannotSend(t *testing.T) {
	for _, to := range []Recipient{{}, Human("invalid"), Run(Identity{OperationID: "one"})} {
		if q, err := Prepare(to); err != domain.ErrTurnInvalid || q != (Question{}) {
			t.Fatal(q, err)
		}
		if _, err := (Question{}).Dispatch(to); err != domain.ErrTurnCorrelation {
			t.Fatal(err)
		}
	}
}
