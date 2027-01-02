package access

import (
	"context"
	"testing"
)

func TestSessionStatusReadsTheCurrentStore(t *testing.T) {
	calls := 0
	held := Root{Store: func() Held { calls++; return currentStore{} }}
	for i := 1; i <= 2; i++ {
		gen, approval, err := held.SessionStatus(t.Context())
		if gen != 5 || !approval || err != nil || calls != i {
			t.Fatal(gen, approval, err, calls)
		}
	}
}

type currentStore struct {
	Held
}

func (currentStore) Status(context.Context) (Status, error) {
	return Status{
		Generation:      5,
		ApprovalPresent: true,
	}, nil
}
