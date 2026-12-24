package admission

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

var _ client.Admission = (*Semaphore)(nil)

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

// lateEndedContext wraps a real cancellable context. Its first Err call (the
// pre-check) sees a live context; its second call, which Enter makes only after
// taking the slot, cancels the real context first. That reaches the
// post-acquisition recheck deterministically with a compliant context.
type lateEndedContext struct {
	context.Context
	cancel context.CancelFunc
	calls  atomic.Int32
	slot   *Semaphore
	held   atomic.Bool // the slot was occupied when cancellation fired
}

func (c *lateEndedContext) Err() error {
	if c.calls.Add(1) == 2 {
		c.held.Store(len(c.slot.slot) == 1)
		c.cancel()
	}
	return c.Context.Err()
}

// A context that ends while the slot is free is never admitted, and the
// refused caller leaves the slot free for a live one.
func TestEndedContextNeverAdmittedWhenSlotFree(t *testing.T) {
	for i := 0; i < 200; i++ {
		s := New()
		inner, cancelInner := context.WithCancel(context.Background())
		ctx := &lateEndedContext{Context: inner, cancel: cancelInner, slot: s}
		if err := s.Enter(ctx); !errors.Is(err, context.Canceled) {
			cancelInner()
			t.Fatalf("round %d: Enter with a context that ended after the slot was taken = %v, want context.Canceled", i, err)
		}
		if ctx.calls.Load() < 2 || !ctx.held.Load() {
			t.Fatalf("round %d: Enter did not recheck the context after taking the slot", i)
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
