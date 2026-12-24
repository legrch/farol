package publication

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestBorrowedReadsTheRootUnderTheCallersGates(t *testing.T) {
	h := newHarness(t)
	root := Borrow(h.svc)
	h.effects.Lock()
	h.state.Lock()
	if _, _, ok := root.Known(); ok || root.Unknown() || root.Retiring() {
		t.Fatal("empty root")
	}
	h.svc.known = &Known{Publication: connector.Publication{Fence: "4"}, Approval: authority.Approval{OwnerID: "owner", Capabilities: []authority.Capability{authority.Read}}}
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
	if err := root.Commit(1, true, func() { installed++ }); !errors.Is(err, ErrCrossed) || installed != 1 {
		t.Fatal("crossed commit", err, installed)
	}
	if !h.svc.unknown {
		t.Fatal("crossed commit left the root known")
	}
}

func TestBorrowedActivatesOnlyTheWithdrawnRevision(t *testing.T) {
	h := newHarness(t)
	root := Borrow(h.svc)
	if _, err := h.svc.withdraw(); err != nil {
		t.Fatal(err)
	}
	if err := root.Activate(2); err == nil || root.Active(1) {
		t.Fatal("another revision activated", err)
	}
	if err := root.Activate(1); err != nil || !root.Active(1) || h.svc.unknown {
		t.Fatal(err)
	}
	if err := root.Activate(1); err == nil || h.svc.unknown {
		t.Fatal("active revision activated again", err)
	}
}

func TestBorrowedPoisonsItsService(t *testing.T) {
	h := newHarness(t)
	Borrow(h.svc).Poison()
	if !h.svc.unknown {
		t.Fatal("poison")
	}
}
