package handoff

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Settle is the first part of the end: it takes no more, waits for the change and
// ends no lifetime. What it could not wait for stays unknown in Retire.
func TestSettleWaitsForAChangeAndEndsNoLifetime(t *testing.T) {
	s := served(Rights{See: true, Control: true}, nil)
	release, answered := held(t, s, s.create)
	settled := make(chan struct{})
	go func() { s.Settle(context.Background()); close(settled) }()
	select {
	case <-settled:
		t.Fatal("settled over a change under way")
	case <-time.After(50 * time.Millisecond):
	}
	release()
	<-settled
	if <-answered != nil || s.retired.Load() != 0 {
		t.Fatal("the lifetime was ended", s.retired.Load())
	}
	if err := s.catalogue(); err != task.ErrUnavailable {
		t.Fatal(err)
	}
	if err := s.Retire(context.Background()); err != nil || s.retired.Load() != 1 {
		t.Fatal(err, s.retired.Load())
	}
	(*Run)(nil).Settle(context.Background())

	s = served(Rights{See: true, Control: true}, nil)
	s.patience = 20 * time.Millisecond
	release, _ = held(t, s, s.create)
	s.Settle(context.Background())
	release()
	if err := s.Retire(context.Background()); !errors.Is(err, task.ErrUnknown) || s.retired.Load() != 1 {
		t.Fatal("a change that outlasted the wait", err, s.retired.Load())
	}
}

// A change under way is unknown under an ended context at once, and stays so
// though it returned before the lifetime ended.
func TestAChangeUnderWayIsUnknownToAnEndedContext(t *testing.T) {
	s := served(Rights{See: true, Control: true}, nil)
	release, answered := held(t, s, s.create)
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	s.Settle(ended)
	release()
	<-answered
	for range 2 {
		if err := s.Retire(ended); !errors.Is(err, task.ErrUnknown) || s.retired.Load() != 1 {
			t.Fatal(err, s.retired.Load())
		}
	}
}
