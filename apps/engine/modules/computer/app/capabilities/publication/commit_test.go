package publication

import (
	"context"
	"errors"
	"testing"
)

// Commit installs under the fence and the root state gates and activates
// after the install; a fence that moved, activated or exhausted after the
// effect installs nothing and leaves the root unknown.
func TestCommitInstallsOrMarksTheRootUnknown(t *testing.T) {
	h := newHarness(t)
	fence, _ := h.svc.withdraw()
	var fenceHeld, stateHeld, activeDuring bool
	install := func() {
		fenceHeld, stateHeld, activeDuring = mutexHeld(&h.fence), mutexHeld(&h.state), h.svc.activation.Active
	}
	if err := h.svc.Commit(fence, false, install); err != nil || !fenceHeld || !stateHeld || activeDuring || h.svc.activation.Active {
		t.Fatal("publication commit", err, fenceHeld, stateHeld)
	}
	if err := h.svc.Commit(fence, true, install); err != nil || activeDuring || !h.svc.activation.Active || h.svc.unknown {
		t.Fatal("admission commit", err)
	}
	for name, edit := range map[string]func(*Capability){
		"active":    func(s *Capability) { s.activation.Active = true },
		"exhausted": func(s *Capability) { s.activation.Exhausted = true },
		"moved":     func(s *Capability) { s.activation.Revision++ },
	} {
		h := newHarness(t)
		fence, _ := h.svc.withdraw()
		edit(h.svc)
		installed := false
		err := h.svc.Commit(fence, true, func() { installed = true })
		if !errors.Is(err, errCrossed) || installed || !h.svc.unknown || h.svc.activation.Revision < fence {
			t.Fatal(name, err, installed)
		}
		if mutexHeld(&h.fence) || mutexHeld(&h.state) {
			t.Fatal(name, "kept a gate")
		}
	}
	h = newHarness(t)
	fence, _ = h.svc.withdraw()
	if err := h.svc.Commit(fence, false, nil); err != nil {
		t.Fatal("commit without install", err)
	}
}

// A fresh service has no withdrawn revision to commit at: revision zero is
// never installed or activated, and the root becomes unknown.
func TestCommitRefusesRevisionZeroOnAFreshService(t *testing.T) {
	h := newHarness(t)
	installed := false
	err := h.svc.Commit(0, true, func() { installed = true })
	active := h.svc.Active(0)
	if !errors.Is(err, errCrossed) || installed || active || h.svc.activation.Active || !h.svc.unknown || h.svc.activation.Revision != 0 {
		t.Fatal("revision zero committed", err, installed, active)
	}
}

func TestBorrowedDrivesTheFenceOfItsService(t *testing.T) {
	h := newHarness(t)
	root := h.svc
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
