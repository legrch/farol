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
	if _, err := (committing{root: h.svc, install: install}).Commit(context.Background(), CommitCommand{Fence: fence}); err != nil || !fenceHeld || !stateHeld || activeDuring || h.svc.activation.Active {
		t.Fatal("publication commit", err, fenceHeld, stateHeld)
	}
	if _, err := (committing{root: h.svc, install: install}).Commit(context.Background(), CommitCommand{Fence: fence, Activate: true}); err != nil || activeDuring || !h.svc.activation.Active || h.svc.unknown {
		t.Fatal("admission commit", err)
	}
	for name, edit := range map[string]func(*Service){
		"active":    func(s *Service) { s.activation.Active = true },
		"exhausted": func(s *Service) { s.activation.Exhausted = true },
		"moved":     func(s *Service) { s.activation.Revision++ },
	} {
		h := newHarness(t)
		fence, _ := h.svc.withdraw()
		edit(h.svc)
		installed := false
		_, err := (committing{root: h.svc, install: func() { installed = true }}).Commit(context.Background(), CommitCommand{Fence: fence, Activate: true})
		if !errors.Is(err, errCrossed) || installed || !h.svc.unknown || h.svc.activation.Revision < fence {
			t.Fatal(name, err, installed)
		}
		if mutexHeld(&h.fence) || mutexHeld(&h.state) {
			t.Fatal(name, "kept a gate")
		}
	}
	h = newHarness(t)
	fence, _ = h.svc.withdraw()
	if _, err := (committing{root: h.svc}).Commit(context.Background(), CommitCommand{Fence: fence}); err != nil {
		t.Fatal("commit without install", err)
	}
}

// A fresh service has no withdrawn revision to commit at: revision zero is
// never installed or activated, and the root becomes unknown.
func TestCommitRefusesRevisionZeroOnAFreshService(t *testing.T) {
	h := newHarness(t)
	installed := false
	_, err := (committing{root: h.svc, install: func() { installed = true }}).Commit(context.Background(), CommitCommand{Fence: 0, Activate: true})
	active, _ := h.svc.Active(context.Background(), ActiveQuery{Fence: 0})
	if !errors.Is(err, errCrossed) || installed || active.Active || h.svc.activation.Active || !h.svc.unknown || h.svc.activation.Revision != 0 {
		t.Fatal("revision zero committed", err, installed, active.Active)
	}
}
