package start

import (
	"context"
	"errors"
	"slices"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// haltedAnswer is what one halt answered.
type haltedAnswer struct {
	capabilityport.Halted
	Confirmed bool
}

func halted(t *testing.T, s *Capability, command capabilityport.OriginalHalt) haltedAnswer {
	t.Helper()
	result, err := s.Halt(context.Background(), command)
	if err != nil && !errors.Is(err, errStopUnconfirmed) {
		t.Fatal(err)
	}
	return haltedAnswer{result, err == nil}
}

func TestAHaltUnderAnOriginalStop(t *testing.T) {
	admitted := func(context.Context) bool { return true }
	for name, command := range map[string]struct {
		holds   bool
		command capabilityport.OriginalHalt
	}{
		"without holds": {false, capabilityport.OriginalHalt{
			Parent: "parent",
			Admit:  admitted,
		}},
		"without parent": {true, capabilityport.OriginalHalt{Admit: admitted}},
		"without admit":  {true, capabilityport.OriginalHalt{Parent: "parent"}},
		"not admitted": {true, capabilityport.OriginalHalt{
			Parent: "parent",
			Admit:  func(context.Context) bool { return false },
		}},
	} {
		w, s := connected(t)
		w.reserved, w.claimed = command.holds, command.holds
		if got := halted(t, s, command.command); got.Confirmed || len(w.calls()) != 0 {
			t.Fatal(name, got.Confirmed, w.calls())
		}
	}
	// A check has the slot, not the caller.
	beside, stops := connected(t)
	beside.reserved, beside.shared = true, true
	if got := halted(t, stops, capabilityport.OriginalHalt{
		Parent: "parent",
		Admit:  admitted,
	}); got.Confirmed || len(beside.calls()) != 0 {
		t.Fatal("beside a check", got.Confirmed, beside.calls())
	}
	// Nobody can say that the reservation is the caller's.
	unowned, unproved := connected(t)
	unowned.ownerless, unowned.claimed = true, true
	if got := halted(t, unproved, capabilityport.OriginalHalt{
		Parent: "parent",
		Admit:  admitted,
	}); got.Confirmed || len(unowned.calls()) != 0 {
		t.Fatal("without an owner", got.Confirmed, unowned.calls())
	}
	w, s := connected(t)
	w.reserved, w.claimed = true, true
	closure := capabilityport.Closure{
		Closed:            true,
		OperationID:       "closed",
		Digest:            "digest",
		BackendGeneration: w.binding.BackendGeneration,
		RuntimeID:         w.binding.RuntimeID,
	}
	got := halted(t, s, capabilityport.OriginalHalt{
		Parent: "parent",
		Admit:  admitted,
	})
	// The journal restricts by itself: it is not read for its own stop.
	if !got.Confirmed || got.Revision != w.revision() || got.Closure != closure ||
		!slices.Equal(w.calls(), wholeStop[2:]) ||
		!slices.Equal(w.orders, []capabilityport.CloseOrder{{
			Ended:              connector.EndedByChange,
			OriginalStopParent: "parent",
			ClientGone:         true,
		}}) {
		t.Fatal(got, w.calls(), w.orders)
	}
}
