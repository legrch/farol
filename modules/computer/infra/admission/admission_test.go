package admission

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/modules/computer/app/port"
)

var _ port.Admission = (*Semaphore)(nil)

const wait = 5 * time.Second

func TestSecondEnterBlocksUntilLeave(t *testing.T) {
	s := New()
	if err := s.Enter(context.Background()); err != nil {
		t.Fatalf("first Enter: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Enter(context.Background()) }()
	select {
	case err := <-done:
		t.Fatalf("second Enter returned %v while the slot was held", err)
	case <-time.After(50 * time.Millisecond):
	}
	s.Leave()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("second Enter: %v", err)
		}
	case <-time.After(wait):
		t.Fatal("second Enter not admitted after Leave")
	}
	s.Leave()
}

func TestCancelledWaiterDoesNotTakeSlot(t *testing.T) {
	s := New()
	if err := s.Enter(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Enter(ctx) }()
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled waiter was admitted")
		}
	case <-time.After(wait):
		t.Fatal("cancelled waiter did not return")
	}
	s.Leave()
	ctx2, cancel2 := context.WithTimeout(context.Background(), wait)
	defer cancel2()
	if err := s.Enter(ctx2); err != nil {
		t.Fatalf("Enter after holder Leave: %v", err)
	}
	s.Leave()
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
