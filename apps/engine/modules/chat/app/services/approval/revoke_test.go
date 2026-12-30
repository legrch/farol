package approval

import (
	"context"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	domainapproval "github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
)

func TestCurrentGrantNeverReturnsAfterReplacementOrRevoke(t *testing.T) {
	s, _, _ := fixture(t)
	old := approve(t, s, "first", 0)
	second := approve(t, s, "second", 1) // Explicit replacement, same principal.
	refused(t, old, context.Background(), testScope, "first", observation(), domainapproval.Stale)
	accepted(t, second, "second")
	if got, err := revokeOn(s, context.Background(), 2); got != 3 || err != nil {
		t.Fatal(got, err)
	}
	third := approve(t, s, "third", 3) // Same principal returns after withdrawal.
	for _, old := range []*grant{old, second} {
		refused(t, old, context.Background(), testScope, old.approval.ApprovalID, observation(), domainapproval.Stale)
	}
	accepted(t, third, "third")
	revision(t, s, 4)
}

func TestCapacityStillAllowsWithdrawal(t *testing.T) {
	s, _, clock := fixture(t)
	var current *grant
	for n := 0; n < domainapproval.MaxApprovalIDs; n++ {
		current = approve(t, s, fmt.Sprintf("approval-%d", n), uint64(n))
	}
	if g, err := approveOn(s, context.Background(), "overflow", domainapproval.MaxApprovalIDs, observation()); g != nil || err != domainapproval.Capacity {
		t.Fatal(g != nil, err)
	}
	accepted(t, current, "approval-1023")
	clock.now = 0 // Withdrawal works even with an unavailable clock.
	if got, err := revokeOn(s, context.Background(), domainapproval.MaxApprovalIDs); got != domainapproval.MaxApprovalIDs+1 || err != nil {
		t.Fatal(got, err)
	}
	refused(t, current, context.Background(), testScope, "approval-1023", observation(), domainapproval.Stale)
	if g, err := approveOn(s, context.Background(), "overflow", domainapproval.MaxApprovalIDs+1, observation()); g != nil || err != domainapproval.Capacity {
		t.Fatal(g != nil, err)
	}
	if g, err := approveOn(s, context.Background(), "approval-0", domainapproval.MaxApprovalIDs+1, observation()); g != nil || err != domainapproval.Mismatch {
		t.Fatal(g != nil, err)
	}
	if got, err := revokeOn(s, context.Background(), domainapproval.MaxApprovalIDs+1); got != domainapproval.MaxApprovalIDs+1 || err != nil {
		t.Fatal(got, err)
	}
}

func TestCallbackAndRevokeAreSerialized(t *testing.T) {
	s, _, _ := fixture(t)
	g := approve(t, s, "selected", 0)
	entered, withdrawStarted := make(chan struct{}), make(chan struct{})
	checked, withdrawn := make(chan error, 1), make(chan error, 1)
	go func() {
		checked <- g.WithCurrent(context.Background(), testScope, "selected", observation(), func(account.Approval) error {
			close(entered)
			<-withdrawStarted // Synthetic synchronization only; production forbids IO.
			return nil
		})
	}()
	<-entered
	go func() {
		close(withdrawStarted)
		_, err := revokeOn(s, context.Background(), 1)
		withdrawn <- err
	}()
	if err := <-checked; err != nil {
		t.Fatal(err)
	}
	if err := <-withdrawn; err != nil {
		t.Fatal(err)
	}
	refused(t, g, context.Background(), testScope, "selected", observation(), domainapproval.Stale)
}
