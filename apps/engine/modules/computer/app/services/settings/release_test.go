package settings

import (
	"context"
	"testing"
	"time"
)

func TestAHoldEndsAfterItsCallerHasGone(t *testing.T) {
	s, w := open(t, verified(t))
	s.leases["x"] = w
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	answer(t)(s.Release(gone, ReleaseCommand{OperationID: "x"}))
	if w.order() != "release" {
		t.Fatal("still held")
	}
}

// A completed edit's release waits behind no other change: its caller would
// read the answer as lost.
func TestAHoldEndsWhileAnotherChangeHasTheTurn(t *testing.T) {
	s, w := open(t, verified(t))
	s.leases["x"] = w
	s.turn.lock()
	defer s.turn.unlock()
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		bounded, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
		defer cancel()
		_, _ = s.Release(bounded, ReleaseCommand{OperationID: "x"})
	}()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the release waits for the turn")
	}
	if w.order() != "release" {
		t.Fatal("still held")
	}
}
