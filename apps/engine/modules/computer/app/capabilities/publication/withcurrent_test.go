package publication

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/tests/support/refusal"
)

// WithCurrent holds F, then R, across one inspection of a copy, and returns
// its refusal unchanged.
func TestWithCurrentInspectsUnderTheFenceAndStateGates(t *testing.T) {
	h := newHarness(t)
	h.svc.activation.Revision, h.svc.activation.Active, h.svc.activation.Exhausted, h.svc.unknown = 3, true, true, true
	h.svc.known = &publication.Known{
		Publication:  identity.Publication{Fence: "3"},
		RefreshCount: 2,
	}
	var seen publication.Current
	var fence, state bool
	if err := h.svc.WithCurrent(context.Background(), func(c publication.Current) error {
		seen, fence, state = c, mutexHeld(&h.fence), mutexHeld(&h.state)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !fence || !state || seen.Revision != 3 || !seen.Active || !seen.Exhausted || !seen.Unknown || seen.Known == h.svc.known ||
		seen.Known.Publication.Fence != "3" || seen.Known.RefreshCount != 2 {
		t.Fatal(seen, fence, state)
	}
	refused := errors.New("refused")
	if err := h.svc.WithCurrent(context.Background(), func(publication.Current) error { return refused }); !refusal.Is(err, refused) {
		t.Fatal(err)
	}
	if err := h.svc.WithCurrent(context.Background(), nil); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal(err)
	}
	if mutexHeld(&h.fence) || mutexHeld(&h.state) {
		t.Fatal("gate left held")
	}
}
