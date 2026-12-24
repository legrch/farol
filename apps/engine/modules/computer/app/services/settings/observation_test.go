package settings

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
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

// What is served is captured with the document and its sequence, at each mark.
// A waiter that was not there for a withdrawal and the publication after it
// therefore reads another publication than the one it held.
func TestAStateCarriesWhatWasServedAtItsMark(t *testing.T) {
	w := &world{t: t, file: verified(t)}
	s, _ := initialize(t, w)
	ctx := t.Context()
	if held, _ := s.Snapshot(ctx, SnapshotQuery{}); held.Served.Kind != peer.ServedNone {
		t.Fatalf("served before an authority: %+v", held.Served)
	}
	if out, err := s.Attach(ctx, AttachCommand{Authority: w}); err != nil || out.Status != Done {
		t.Fatal(out, err)
	}
	first, err := s.Publish(ctx, PublishCommand{})
	if err != nil || first.Served.Publication == nil || first.Served.Publication.Fence != "1" {
		t.Fatal("the first publication", first, err)
	}

	// The authority's own change shows only with the next mark.
	w.served = false
	if held, _ := s.Snapshot(ctx, SnapshotQuery{}); held.Sequence != first.Sequence || held.Served != first.Served {
		t.Fatalf("read past the mark: %+v", held.Served)
	}

	if _, err := s.Publish(ctx, PublishCommand{}); err != nil {
		t.Fatal(err)
	}
	late, err := s.Watch(ctx, WatchQuery{After: first.Sequence})
	if err != nil || late.Served.Kind != peer.ServedGranted || late.Served.Publication.Fence != "2" || late.Sequence <= first.Sequence {
		t.Fatalf("after the withdrawal and the publication: %+v %v", late, err)
	}
}
