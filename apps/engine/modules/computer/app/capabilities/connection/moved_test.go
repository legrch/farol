package connection

import "testing"

func TestMovedWakesCurrentWaitersAndLeavesTheNextWaitOpen(t *testing.T) {
	s := serve(t, &world{})
	_, before, _ := s.look(t.Context())
	s.Moved()
	select {
	case <-before:
	default:
		t.Fatal("the current wait is still open")
	}
	_, after, _ := s.look(t.Context())
	select {
	case <-after:
		t.Fatal("the next wait was closed too")
	default:
	}
}

// Composition hands out a callback before the owner exists and takes it late.
func TestWindowUsesTheLateConnection(t *testing.T) {
	var owner *Capability
	moved := func() { owner.Moved() }
	owner = serve(t, &world{})
	changed := owner.changed
	moved()
	select {
	case <-changed:
	default:
		t.Fatal("file change did not wake the current desktop")
	}
}
