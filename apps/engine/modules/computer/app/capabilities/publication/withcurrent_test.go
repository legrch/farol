package publication

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
)

// WithCurrent holds F, then R, across one inspection of a copy, and returns
// its refusal unchanged.
func TestWithCurrentInspectsUnderTheFenceAndStateGates(t *testing.T) {
	h := newHarness(t)
	h.svc.activation.Revision, h.svc.activation.Active, h.svc.activation.Exhausted, h.svc.unknown = 3, true, true, true
	h.svc.known = &rules.Known{Publication: wire.Publication{Fence: "3"}, RefreshCount: 2}
	var seen rules.Current
	var fence, state bool
	if err := h.svc.WithCurrent(context.Background(), func(c rules.Current) error {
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
	if err := h.svc.WithCurrent(context.Background(), func(rules.Current) error { return refused }); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	if err := h.svc.WithCurrent(context.Background(), nil); !errors.Is(err, errUnavailable) {
		t.Fatal(err)
	}
	if mutexHeld(&h.fence) || mutexHeld(&h.state) {
		t.Fatal("gate left held")
	}
}
