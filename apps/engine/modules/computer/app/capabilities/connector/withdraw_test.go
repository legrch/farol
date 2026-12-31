package connector_test

import (
	"testing"

	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestWithdrawalNegativeBeforePersistenceAndLateCommitStaysUnavailable(t *testing.T) {
	f := newFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	f.journal.publishHook = func() { close(entered); <-release }
	done := make(chan error, 1)
	go func() { done <- f.owner.Publish(ctx) }()
	<-entered
	f.journal.withdrawHook = func() {
		_, err := f.owner.Reconnect(ctx)
		refused(t, err) // No owner gate held by journal call.
	}
	refused(t, f.owner.Withdraw(ctx)) // Publication has not yet reached the journal.
	close(release)
	// The withdrawal fenced the owner, but the journal acknowledged the late
	// write, so the publication outcome is unknown, never a clean refusal.
	if late := <-done; kernel.Of(late) != kernel.Unknown {
		t.Fatal("late acknowledged commit under a fence was not unknown", late)
	}
	if f.journal.p == nil {
		t.Fatal("fixture did not model late commit")
	}
	_, err := f.owner.Reconnect(ctx)
	refused(t, err)
	refused(t, f.owner.Publish(ctx))
	refused(t, f.owner.Withdraw(ctx))
	if f.journal.publishes.Load() != 1 || f.journal.withdrawals.Load() != 1 {
		t.Fatal("late commit replayed")
	}
}
