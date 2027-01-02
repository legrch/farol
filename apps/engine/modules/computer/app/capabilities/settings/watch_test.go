package settings

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/tests/support/settingsfixture"
)

func TestWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(settingsfixture.Complete(Deps{
			Documents: &world{},
			History:   &world{},
			IDs:       freshIDs(func() string { return "" }),
		}))
		first := s.Watch(t.Context(), 0)
		if first.Sequence != 1 || first.Error != codeReadFailed {
			t.Fatalf("first: %+v", first)
		}

		answered := make(chan *Awaited)
		wait := func(ctx context.Context) {
			go func() {
				shown := s.Watch(ctx, first.Sequence)
				answered <- shown
			}()
		}
		// The caller's time ends with nothing new.
		limited, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		wait(limited)
		if shown := <-answered; shown.Sequence != first.Sequence {
			t.Fatalf("after its time: %+v", shown)
		}
		// A write of the owner's own wakes the wait.
		wait(t.Context())
		synctest.Wait()
		s.lose()
		if shown := <-answered; shown.Sequence <= first.Sequence {
			t.Fatalf("after a change: %+v", shown)
		}
		s.Quiesce(t.Context())
		last := s.Watch(t.Context(), 1<<60)
		if last == nil || !last.Quiet {
			t.Fatal("a quiet owner keeps a caller waiting")
		}
	})
}
