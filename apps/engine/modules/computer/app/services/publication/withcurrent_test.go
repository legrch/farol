package publication

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// WithCurrent holds F, then R, across one inspection of a copy, and returns
// its refusal unchanged.
func TestWithCurrentInspectsUnderTheFenceAndStateGates(t *testing.T) {
	h := newHarness(t)
	h.svc.activation.Revision, h.svc.activation.Active, h.svc.activation.Exhausted, h.svc.unknown = 3, true, true, true
	h.svc.known = &Known{Publication: wire.Publication{Fence: "3"}, RefreshCount: 2}
	var seen Current
	var fence, state bool
	if _, err := h.svc.WithCurrent(context.Background(), WithCurrentQuery{Inspect: func(c Current) error {
		seen, fence, state = c, mutexHeld(&h.fence), mutexHeld(&h.state)
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	if !fence || !state || seen.Revision != 3 || !seen.Active || !seen.Exhausted || !seen.Unknown || seen.Known == h.svc.known ||
		seen.Known.Publication.Fence != "3" || seen.Known.RefreshCount != 2 {
		t.Fatal(seen, fence, state)
	}
	refused := errors.New("refused")
	if out, err := h.svc.WithCurrent(context.Background(), WithCurrentQuery{Inspect: func(Current) error { return refused }}); out != nil || !errors.Is(err, refused) {
		t.Fatal(out, err)
	}
	if out, err := h.svc.WithCurrent(context.Background(), WithCurrentQuery{}); out != nil || !errors.Is(err, errUnavailable) {
		t.Fatal(out, err)
	}
	if mutexHeld(&h.fence) || mutexHeld(&h.state) {
		t.Fatal("gate left held")
	}
}
