//go:build darwin || linux

package lifecycle

import (
	"context"
	"errors"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// The successor of a run whose drain its start has proven is past that run's
// Stop. One that failed to start, or that finds a member alive, is not.
func TestTheSuccessorOfADrainedRunPassesItsStop(t *testing.T) {
	earlier, _, root := fixture(t)
	if err := prepare(earlier, a); err != nil {
		t.Fatal(err)
	}
	member := join(t, earlier, a)
	stop(t, earlier)
	lifetime, _, _ := at(t, root)
	expected := func(name string, started error, unconfirmed bool) {
		t.Helper()
		if err := beginOf(lifetime, ctx, false, true, func(context.Context) error { return started }); !errors.Is(err, started) {
			t.Fatal(name, err)
		}
		if now := observe(t, lifetime); now.Unconfirmed != unconfirmed {
			t.Fatal(name, now)
		}
	}
	expected("a member lives", nil, true)
	if err := earlier.Leave(ctx, capabilityport.LeaveParams{
		Member:            member,
		EffectsUnresolved: false,
	}); err != nil {
		t.Fatal(err)
	}
	expected("the drain was not proven", errDisk, true)
	expected("the drain was proven", nil, false)
	// What is stopped from here on is this run's to confirm.
	stop(t, lifetime)
	expected("a Stop of this run", nil, true)
}
