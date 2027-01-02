package host

import (
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
)

// open is an owner the desktop has pushed to, with nothing under way.
func open(t *testing.T) *Capability {
	t.Helper()
	c := New(confirmed{})
	c.Push(1, host.Snapshot{})
	return c
}

func TestQuitStaysClosed(t *testing.T) {
	c := open(t)
	c.Push(4, host.Snapshot{Quit: true})
	c.Push(5, host.Snapshot{})
	if !c.Facts().Closed {
		t.Fatal("Quit never opens")
	}
}

// Whoever holds the settings turn asks Closed there while the push of a Quit
// arrives: neither waits for the other, whatever else is under way.
func TestAQuitIsPushedWhileADrainAsksInsideItsTurn(t *testing.T) {
	c := open(t)
	release := c.Quiet()
	var turn sync.Mutex
	turn.Lock()
	defer turn.Unlock()
	done := make(chan bool)
	go func() {
		done <- c.Push(2, host.Snapshot{Quit: true})
	}()
	select {
	case applied := <-done:
		if !applied || !c.Facts().Closed {
			t.Fatal("not taken")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the push waited")
	}
	release()
}
