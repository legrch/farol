package connection

import "testing"

func TestMovedWakesCurrentWaitersAndLeavesTheNextWaitOpen(t *testing.T) {
	s := serve(t, &world{})
	_, before, _ := s.look(t.Context())
	if _, err := s.Moved(t.Context(), MovedCommand{}); err != nil {
		t.Fatal(err)
	}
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
