package host

import (
	"context"
	"sync"
	"testing"
	"time"
)

// open is an owner the desktop has pushed to, with nothing under way.
func open(t *testing.T) *Service {
	t.Helper()
	s := New(Dependencies{})
	push(t, s, 1, Snapshot{})
	return s
}

func TestOnlyACalledOffUpdateOpensAgain(t *testing.T) {
	s := open(t)
	push(t, s, 2, Snapshot{Update: true})
	if !facts(t, s).Closed {
		t.Fatal("an update closes")
	}
	push(t, s, 3, Snapshot{})
	if facts(t, s).Closed {
		t.Fatal("a called off update opens")
	}
	push(t, s, 4, Snapshot{Quit: true, Update: true})
	push(t, s, 5, Snapshot{})
	if !facts(t, s).Closed {
		t.Fatal("Quit never opens")
	}
}

// Whoever holds the settings turn asks Closed there while the push of a Quit
// arrives: neither waits for the other, whatever else is under way.
func TestAQuitIsPushedWhileADrainAsksInsideItsTurn(t *testing.T) {
	s := open(t)
	release := quiet(t, s)
	var turn sync.Mutex
	turn.Lock()
	defer turn.Unlock()
	done := make(chan bool)
	go func() {
		result, err := s.Push(context.Background(), PushCommand{Counter: 2, Snapshot: Snapshot{Quit: true}})
		done <- err == nil && result.Applied
	}()
	select {
	case applied := <-done:
		if !applied || !facts(t, s).Closed {
			t.Fatal("not taken")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the push waited")
	}
	release()
}
