package process

import "testing"

func TestOwnedCompletionKnownOnceIsNotTerminalProof(t *testing.T) {
	f := newOwnedFixture(t, nil, nil, true)
	f.child.running = true
	accesses := f.lease.accesses
	completeOwned(t, f)
	completeOwned(t, f)
	if !f.s.completed || f.s.terminal || f.child.waits.Load() != 1 || f.child.reads != 0 || f.child.cancels != 0 ||
		f.lease.accesses != accesses || f.launch.calls != 1 || f.r.calls != 1 {
		t.Fatal("completion inferred terminal state, admission or another effect")
	}
	unknown(t, refuseOwned(t, f.s))
	if !f.s.uncertain || f.s.terminal {
		t.Fatal("notification turned running output into terminal proof")
	}
}
