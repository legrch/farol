package fake

import (
	"context"
	"errors"
	"testing"
	"time"
)

var _ interface {
	Enter(context.Context) error
	Leave()
} = (*Admission)(nil)

func TestAdmissionBlocksWhileHeldAndCountsEnterAndLeave(t *testing.T) {
	a := NewAdmission()
	a.Hold()
	done := make(chan error, 1)
	go func() { done <- a.Enter(context.Background()) }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := a.AwaitWaiting(ctx, 1); err != nil {
		t.Fatal("the Enter never waited", err)
	}
	select {
	case err := <-done:
		t.Fatal("Enter passed a held slot", err)
	default:
	}
	if enters, leaves := a.Counts(); enters != 0 || leaves != 0 {
		t.Fatal("a held slot counted an Enter", enters, leaves)
	}
	a.Release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := a.AwaitWaiting(ctx, 0); err != nil || a.Waiting() != 0 {
		t.Fatal("the admitted caller still waits", err)
	}
	a.Leave()
	if enters, leaves := a.Counts(); enters != 1 || leaves != 1 {
		t.Fatal("counts", enters, leaves)
	}
}

func TestAdmissionRefusesNilEndedAndCancelledWaiters(t *testing.T) {
	a := NewAdmission()
	if err := a.Enter(nil); !errors.Is(err, ErrNilContext) {
		t.Fatal("nil context admitted", err)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if err := a.Enter(ended); !errors.Is(err, context.Canceled) {
		t.Fatal("ended context admitted", err)
	}
	a.Hold()
	waiting, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- a.Enter(waiting) }()
	bound, release := context.WithTimeout(context.Background(), 5*time.Second)
	defer release()
	if err := a.AwaitWaiting(bound, 1); err != nil {
		t.Fatal(err)
	}
	stop()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled waiter admitted", err)
	}
	a.Release()
	if enters, leaves := a.Counts(); enters != 0 || leaves != 0 || a.Waiting() != 0 {
		t.Fatal("a refused Enter was counted", enters, leaves)
	}
}

func TestAdmissionAwaitWaitingEndsWithItsContext(t *testing.T) {
	a := NewAdmission()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := a.AwaitWaiting(ctx, 1); !errors.Is(err, context.Canceled) {
		t.Fatal("await outlived its context", err)
	}
}
