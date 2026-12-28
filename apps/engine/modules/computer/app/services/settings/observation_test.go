package settings

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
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
	if held, _ := s.Snapshot(ctx, SnapshotQuery{}); held.Served.Kind != settings.ServedNone {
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
	if err != nil || late.Served.Kind != settings.ServedGranted || late.Served.Publication.Fence != "2" || late.Sequence <= first.Sequence {
		t.Fatalf("after the withdrawal and the publication: %+v %v", late, err)
	}
}

// The next state starts an approval left unpublished and does not wait for it: what
// comes of that is a later state.
func TestTheNextStateStartsWhatIsOwed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w := open(t, verified(t))
		s.unserved()
		reached, release := make(chan struct{}), make(chan struct{})
		w.on = map[string]func(){"withdraw": func() { close(reached); <-release }}
		first, err := s.Next(t.Context(), NextQuery{})
		if err != nil || first.Document == nil || first.Quiet || first.Unsettled || first.Served.Kind != settings.ServedNone {
			t.Fatal("the next state waited for the publication", first, err)
		}
		<-reached
		close(release)
		waiting, done := context.WithTimeout(t.Context(), time.Minute)
		defer done()
		later, err := s.Next(waiting, NextQuery{After: first.Sequence})
		if err != nil || later.Sequence <= first.Sequence {
			t.Fatal("no later state", later, err)
		}
		synctest.Wait()
		if order := w.order(); order != "withdraw publish" {
			t.Fatal(order)
		}
	})
}

// A retiring owner is waited for no longer.
func TestARetiringOwnerSaysSoAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := open(t, verified(t))
		answered := make(chan *NextResult, 1)
		go func() {
			shown, _ := s.Next(t.Context(), NextQuery{After: 1 << 60})
			answered <- shown
		}()
		synctest.Wait()
		if len(answered) != 0 {
			t.Fatal("answered without a later state")
		}
		if _, err := s.Quiesce(t.Context(), QuiesceCommand{}); err != nil {
			t.Fatal(err)
		}
		if shown := <-answered; !shown.Quiet || shown.Document != nil {
			t.Fatalf("%+v", shown)
		}
	})
}

// A settled read is one behind every change: none under way before it or after it,
// and no write that was never read back.
func TestASettledReadWaitsForWhatIsUnderWay(t *testing.T) {
	for name, row := range map[string]struct {
		unread   bool
		changing []bool
		settled  bool
		looks    int
	}{
		"quiet":            {false, []bool{false, false}, true, 2},
		"a change before":  {false, []bool{true}, false, 1},
		"a change between": {false, []bool{false, true}, false, 2},
		"never read back":  {true, []bool{false}, false, 1},
	} {
		s, w := open(t, verified(t))
		if row.unread {
			w.on = map[string]func(){"saved": func() { w.loads = 1 << 20 }}
			change(t, s, ChangeCommand{Edit: narrow})
		}
		looks := 0
		s.deps.Changing = func() bool {
			looks++
			return looks <= len(row.changing) && row.changing[looks-1]
		}
		waiting, done := context.WithTimeout(t.Context(), 50*time.Millisecond)
		shown, err := s.Next(waiting, NextQuery{Settled: true})
		done()
		if err != nil || shown.Unsettled == row.settled || (shown.Document != nil) != row.settled || looks != row.looks {
			t.Errorf("%s: %+v %v, looked %d times", name, shown, err, looks)
		}
	}
}
