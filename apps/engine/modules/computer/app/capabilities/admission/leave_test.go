package admission

import (
	"context"
	"testing"
	"testing/synctest"
)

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
