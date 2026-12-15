package admission

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/modules/computer/app/port"
)

var _ port.Admission = (*Semaphore)(nil)

const wait = 5 * time.Second

func TestSecondEnterBlocksUntilLeave(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New()
		if err := s.Enter(context.Background()); err != nil {
			t.Fatalf("first Enter: %v", err)
		}
		done := make(chan error, 1)
		go func() { done <- s.Enter(context.Background()) }()
		synctest.Wait()
		select {
		case err := <-done:
			t.Fatalf("second Enter returned %v while the slot was held", err)
		default:
		}
		s.Leave()
		synctest.Wait()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("second Enter: %v", err)
			}
		default:
			t.Fatal("second Enter not admitted after Leave")
		}
		s.Leave()
	})
}

func TestCancelledWaiterDoesNotTakeSlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New()
		if err := s.Enter(context.Background()); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- s.Enter(ctx) }()
		synctest.Wait()
		select {
		case err := <-done:
			t.Fatalf("waiter returned %v before cancellation", err)
		default:
		}
		cancel()
		synctest.Wait()
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("cancelled waiter was admitted")
			}
		default:
			t.Fatal("cancelled waiter did not return")
		}
		s.Leave()
		if err := s.Enter(context.Background()); err != nil {
			t.Fatalf("Enter after holder Leave: %v", err)
		}
		s.Leave()
	})
}

// lateEndedContext reports no error on the first Err check, as a live context
// does at the pre-check, then ends before the select: Done is already closed.
type lateEndedContext struct {
	context.Context
	done  chan struct{}
	calls atomic.Int32
}

func (c *lateEndedContext) Done() <-chan struct{} { return c.done }

func (c *lateEndedContext) Err() error {
	if c.calls.Add(1) == 1 {
		return nil
	}
	return context.Canceled
}

// A context that ends while the slot is free is never admitted, and the
// refused caller leaves the slot free for a live one. The select sees both
// cases ready and picks at random, so many rounds exercise the recheck.
func TestEndedContextNeverAdmittedWhenSlotFree(t *testing.T) {
	for i := 0; i < 200; i++ {
		s := New()
		ctx := &lateEndedContext{Context: context.Background(), done: make(chan struct{})}
		close(ctx.done)
		if err := s.Enter(ctx); err == nil {
			t.Fatalf("round %d: caller with an ended context was admitted", i)
		}
		live, cancel := context.WithTimeout(context.Background(), wait)
		if err := s.Enter(live); err != nil {
			cancel()
			t.Fatalf("round %d: live Enter after refused caller: %v", i, err)
		}
		cancel()
		s.Leave()
	}
}

func TestNilAndEndedContextRefusedWithoutTakingSlot(t *testing.T) {
	s := New()
	//nolint:staticcheck // nil context is the case under test
	if err := s.Enter(nil); err == nil {
		t.Fatal("nil context admitted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Enter(ctx); err == nil {
		t.Fatal("ended context admitted")
	}
	live, stop := context.WithTimeout(context.Background(), wait)
	defer stop()
	if err := s.Enter(live); err != nil {
		t.Fatalf("Enter after refusals: %v", err)
	}
	s.Leave()
}

func TestAtMostOneInside(t *testing.T) {
	s := New()
	var inside, max atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), wait)
			defer cancel()
			if err := s.Enter(ctx); err != nil {
				t.Errorf("Enter: %v", err)
				return
			}
			n := inside.Add(1)
			for {
				m := max.Load()
				if n <= m || max.CompareAndSwap(m, n) {
					break
				}
			}
			time.Sleep(time.Millisecond)
			inside.Add(-1)
			s.Leave()
		}()
	}
	wg.Wait()
	if m := max.Load(); m != 1 {
		t.Fatalf("max concurrently inside = %d, want 1", m)
	}
}
