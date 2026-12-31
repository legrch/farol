package dispatch

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestAWatchThatWasNotTakenIsAskedAgain(t *testing.T) {
	session, e, timers := started(t)
	for i, code := range []string{"backpressure", "handler_backpressure"} {
		e.observed <- failure.New(failure.Unavailable, code)
		fire(t, timers, observeAgain, i+1)
	}
	select {
	case <-session.Over():
		t.Fatal("a read that nobody was asked counted as a Stop")
	default:
	}
	// Any other failure says nothing about a Stop, so it counts as one.
	e.observed <- failure.New(failure.Refused, "COMPUTER_MCP_MEMBER_REVOKED")
	<-session.Over()
	if _, stopping := session.closing(); !stopping {
		t.Fatal("no Stop")
	}
}

// No call can be served before the engine was asked about a Stop.
func TestAStopIsWatchedForBeforeACallIsServed(t *testing.T) {
	e, _, opener := opening(t, "")
	e.asked = make(chan struct{})
	t.Cleanup(e.end)
	ready := make(chan struct{})
	go func() {
		defer close(ready)
		if _, err := opener.Open(context.Background(), "file"); err != nil {
			t.Error(err)
		}
	}()
	select {
	case <-ready:
		t.Fatal("started before the question was out")
	case <-time.After(50 * time.Millisecond):
	}
	close(e.asked)
	<-ready
}
