package settings

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(Dependencies{Documents: &world{}, History: &world{}, NewID: func() string { return "" }})
		first, _ := s.Watch(t.Context(), WatchQuery{})
		if first.Sequence != 1 || first.Error != codeReadFailed {
			t.Fatalf("first: %+v", first)
		}

		answered := make(chan *WatchResult)
		wait := func(ctx context.Context) {
			go func() {
				shown, _ := s.Watch(ctx, WatchQuery{After: first.Sequence})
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
		_, _ = s.Quiesce(t.Context(), QuiesceCommand{})
		last, _ := s.Watch(t.Context(), WatchQuery{After: 1 << 60})
		if last == nil || !last.Quiet {
			t.Fatal("a quiet owner keeps a caller waiting")
		}
	})
}
