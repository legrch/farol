package publication

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
)

func TestBorrowedReadsTheRootUnderTheCallersGates(t *testing.T) {
	h := newHarness(t)
	root := Borrow(h.svc)
	h.effects.Lock()
	h.state.Lock()
	if _, _, ok := root.Known(); ok || root.Unknown() || root.Retiring() {
		t.Fatal("empty root")
	}
	h.svc.known = &rules.Known{Publication: wire.Publication{Fence: "4"}, Approval: authority.Approval{OwnerID: "owner", Capabilities: []authority.Capability{authority.Read}}}
	h.svc.unknown, h.svc.retiring = true, true
	publication, approval, ok := root.Known()
	unknown, retiring := root.Unknown(), root.Retiring()
	h.state.Unlock()
	h.effects.Unlock()
	approval.Capabilities[0] = authority.Write
	if !ok || publication.Fence != "4" || approval.OwnerID != "owner" || h.svc.known.Approval.Capabilities[0] != authority.Read || !unknown || !retiring {
		t.Fatal("record not copied", publication, approval, ok, unknown, retiring)
	}
}

func TestBorrowedDrivesTheFenceOfItsService(t *testing.T) {
	h := newHarness(t)
	root := Borrow(h.svc)
	if _, err := h.svc.withdraw(); err != nil {
		t.Fatal(err)
	}
	if !root.Inactive(1) || root.Inactive(2) || root.Active(1) {
		t.Fatal("withdrawn fence")
	}
	current := new(activationCurrent)
	admission := root.Admission(1, current)
	if err := admission.WithCurrent(context.Background(), nil); err == nil {
		t.Fatal("inactive admission inspected")
	}
	installed := 0
	if err := root.Commit(1, true, func() { installed++ }); err != nil || installed != 1 || !root.Active(1) || root.Inactive(1) {
		t.Fatal("commit", err, installed)
	}
	if err := root.Commit(1, true, func() { installed++ }); !errors.Is(err, errCrossed) || installed != 1 {
		t.Fatal("crossed commit", err, installed)
	}
	if !h.svc.unknown {
		t.Fatal("crossed commit left the root known")
	}
}

func TestBorrowedPoisonsItsService(t *testing.T) {
	h := newHarness(t)
	Borrow(h.svc).Poison()
	if !h.svc.unknown {
		t.Fatal("poison")
	}
}

// WithCurrent holds F, then R, across one inspection of a copy, and returns
// its refusal unchanged.
func TestWithCurrentInspectsUnderTheFenceAndStateGates(t *testing.T) {
	h := newHarness(t)
	h.svc.activation.Revision, h.svc.activation.Active, h.svc.activation.Exhausted, h.svc.unknown = 3, true, true, true
	h.svc.known = &rules.Known{Publication: wire.Publication{Fence: "3"}, RefreshCount: 2}
	var seen rules.Current
	var fence, state bool
	if err := Borrow(h.svc).WithCurrent(context.Background(), func(c rules.Current) error {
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
	if err := Borrow(h.svc).WithCurrent(context.Background(), func(rules.Current) error { return refused }); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	if err := Borrow(h.svc).WithCurrent(context.Background(), nil); !errors.Is(err, errUnavailable) {
		t.Fatal(err)
	}
	if mutexHeld(&h.fence) || mutexHeld(&h.state) {
		t.Fatal("gate left held")
	}
}
