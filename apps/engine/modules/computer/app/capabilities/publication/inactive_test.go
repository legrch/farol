package publication

import (
	"errors"
	"math"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/tests/support/refusal"
)

func inactive(s *Capability, fence uint64) bool {
	return s.Inactive(fence)
}

// Every state of the activation fence and every transition: withdraw
// advances the revision and deactivates, inactive accepts only the exact
// current nonzero revision while withdrawn, activate admits that revision
// once, and the last revision exhausts the fence permanently. A withdrawal is
// refused as the Store is, and an activation as a crossed fence.
func TestActivationFenceStatesAndTransitions(t *testing.T) {
	refused := workspace.Unavailable()
	g := newHarness(t).svc
	if inactive(g, 0) || activate(g, 0) == nil || g.activation.Revision != 0 || g.activation.Active || g.activation.Exhausted {
		t.Fatal("fresh fence admitted revision zero")
	}
	first, err := g.withdraw()
	if err != nil || first != 1 || !inactive(g, 1) || inactive(g, 0) || inactive(g, 2) {
		t.Fatal("first withdrawal", first, err)
	}
	if err := activate(g, 1); err != nil || !g.activation.Active || inactive(g, 1) {
		t.Fatal("exact activation", err)
	}
	if err := activate(g, 1); !errors.Is(err, errCrossed) {
		t.Fatal("second activation of one revision", err)
	}
	second, err := g.withdraw()
	if err != nil || second != 2 || g.activation.Active || !inactive(g, 2) || inactive(g, 1) {
		t.Fatal("withdrawal of an active fence", second, err)
	}
	if err := activate(g, 1); !errors.Is(err, errCrossed) || g.activation.Active {
		t.Fatal("stale activation", err)
	}
	g.activation.Revision = math.MaxUint64 - 1
	last, err := g.withdraw()
	if err != nil || last != math.MaxUint64 || g.activation.Exhausted || !inactive(g, math.MaxUint64) {
		t.Fatal("last revision", last, err)
	}
	for range 2 {
		next, err := g.withdraw()
		if next != 0 || !refusal.Is(err, refused) || !g.activation.Exhausted || g.activation.Active || g.activation.Revision != math.MaxUint64 {
			t.Fatal("exhausted fence moved", next, err)
		}
	}
	if inactive(g, math.MaxUint64) || !errors.Is(activate(g, math.MaxUint64), errCrossed) {
		t.Fatal("exhausted fence admitted")
	}
}
