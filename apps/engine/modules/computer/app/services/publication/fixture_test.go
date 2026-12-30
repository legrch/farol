package publication

import (
	"context"
	"errors"
	"sync"
	"testing"
)

func TestFixtureReadsAndSetsWithoutTheGates(t *testing.T) {
	h := newHarness(t)
	f := FixtureOf(h.svc)
	var own sync.Mutex
	if f.GuardGate(NewGuard(h.svc, &own, context.Background(), guardHost, guardPublication, 1)) != Gate(&own) {
		t.Fatal("fixture guard gate")
	}
	h.effects.Lock()
	h.state.Lock()
	f.SetRevision(3)
	f.SetActive(true)
	f.SetExhausted(true)
	f.SetUnknown(true)
	h.svc.retiring = true
	if f.Revision() != 3 || !f.Active() || !f.Exhausted() || !f.Unknown() || !f.Retiring() || !f.Revoked() {
		t.Fatal("fixture reads")
	}
	h.state.Unlock()
	h.effects.Unlock()
	f.SetActive(false)
	f.SetExhausted(false)
	f.SetUnknown(false)
	if fence, err := f.Withdraw(); err != nil || fence != 4 || !f.Inactive(4) {
		t.Fatal("fixture withdraw", fence, err)
	}
	if err := f.Activate(4); err != nil || !f.Active() || f.Inactive(4) {
		t.Fatal("fixture activate", err)
	}
	if err := f.Activate(4); !errors.Is(err, errCrossed) {
		t.Fatal("fixture second activate", err)
	}
}

// Revision is the fence revision.
func (f Fixture) Revision() uint64 { return f.s.activation.Revision }

// Active reports the fence's active bit.
func (f Fixture) Active() bool { return f.s.activation.Active }

// Exhausted reports whether the fence is exhausted.
func (f Fixture) Exhausted() bool { return f.s.activation.Exhausted }

// Unknown reports the root's uncertainty.
func (f Fixture) Unknown() bool { return f.s.unknown }

// Retiring reports the root's retirement.
func (f Fixture) Retiring() bool { return f.s.retiring }

// Withdraw withdraws the fence, taking the fence gate, as Withdraw does.
func (f Fixture) Withdraw() (uint64, error) { return f.s.withdraw() }

// Activate activates the fence, as the commit of an admission does.
func (f Fixture) Activate(fence uint64) error {
	_, err := (committing{root: f.s}).Commit(context.Background(), CommitCommand{Fence: fence, Activate: true})
	return err
}

// Inactive reports, as Inactive does, whether fence may start an effect.
func (f Fixture) Inactive(fence uint64) bool {
	out, _ := f.s.Inactive(context.Background(), InactiveQuery{Fence: fence})
	return out.Inactive
}

// Revoked reports the root's revocation as the claim set reads it.
func (f Fixture) Revoked() bool { return f.s.revoked() }
