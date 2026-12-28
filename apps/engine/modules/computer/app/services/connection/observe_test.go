package connection

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func watch(t *testing.T, s *Service, after uint64) *WatchResult {
	t.Helper()
	got, err := s.Watch(context.Background(), WatchQuery{After: after})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestAWatchAnswersWhatIsNewAndOtherwiseWaits(t *testing.T) {
	w := &world{}
	s := serve(t, w)
	first := watch(t, s, 0)
	if first.Sequence != 1 || first.Running {
		t.Fatal(first)
	}
	// Nothing moved: the caller's own time ends the wait with the same state.
	waiting, end := context.WithCancel(context.Background())
	end()
	if same, err := s.Watch(waiting, WatchQuery{After: 1}); err != nil || same.Sequence != 1 {
		t.Fatal(same, err)
	}
	// A tunnel that comes by itself tells nobody: the next look finds it.
	next := make(chan *WatchResult, 1)
	go func() {
		got, _ := s.Watch(context.Background(), WatchQuery{After: 1})
		next <- got
	}()
	w.times <- time.Time{}
	w.set(func() { w.state = capability.ConnectionState{Running: true, Runtime: "r"} })
	for {
		select {
		case w.times <- time.Time{}:
			continue
		case got := <-next:
			if got.Sequence != 2 || !got.Running || got.Runtime != "r" {
				t.Fatal(got)
			}
		}
		break
	}
	// A session that only closed is news too.
	bound := connector.Session{Binding: connector.Binding{RuntimeID: "r"}, Open: true}
	for want, session := range []connector.Session{bound, {Binding: bound.Binding, Ended: connector.EndedByLoss}} {
		w.set(func() { w.state.Session = session })
		if got := watch(t, s, uint64(want)+2); got.Sequence != uint64(want)+3 || got.Session != session {
			t.Fatal(got)
		}
	}
	w.set(func() { w.busy = true })
	if _, err := s.Moved(context.Background(), MovedCommand{}); err != nil {
		t.Fatal(err)
	}
	if got := watch(t, s, 4); got.Sequence != 5 || !got.Busy {
		t.Fatal(got)
	}
	w.set(func() { w.restoring = true })
	if _, err := s.Moved(context.Background(), MovedCommand{}); err != nil {
		t.Fatal(err)
	}
	if got := watch(t, s, 5); got.Sequence != 6 || !got.Restoring {
		t.Fatal(got)
	}
	// A recovery gives the connection back too, whatever the resume says.
	w.set(func() { w.restoring, w.state.Recovering = false, true })
	if _, err := s.Moved(context.Background(), MovedCommand{}); err != nil {
		t.Fatal(err)
	}
	if got := watch(t, s, 6); got.Sequence != 7 || !got.Restoring {
		t.Fatal(got)
	}
}

// A look that stalls while a Stop ends cannot number the old state after the new.
func TestALaterNumberIsOfALaterState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &world{}
		s := serve(t, w)
		release, stalled := make(chan struct{}), false
		w.set(func() {
			w.state.Running = true
			w.viewing = func() {
				if !stalled {
					stalled = true
					<-release
				}
			}
		})
		old, late := make(chan *WatchResult, 1), make(chan *WatchResult, 1)
		look := func(out chan<- *WatchResult) {
			got, _ := s.Watch(context.Background(), WatchQuery{})
			out <- got
		}
		go look(old)
		synctest.Wait()
		w.set(func() { w.state.Running = false })
		go look(late)
		synctest.Wait()
		close(release)
		before, after := <-old, <-late
		if !before.Running || after.Running || before.Sequence >= after.Sequence {
			t.Fatal(before, after)
		}
		if now := watch(t, s, 0); now.Running || now.Sequence != after.Sequence {
			t.Fatal(now)
		}
	})
}

func TestTheLastRecoveriesAreKeptInTheirOrder(t *testing.T) {
	w := &world{}
	s := serve(t, w)
	many := make([]capability.ConnectionReport, maxReports+2)
	for i := range many {
		many[i].Code = string(rune('a' + i))
	}
	if _, err := s.Signal(context.Background(), SignalCommand{Event: Network}); err != nil {
		t.Fatal(err)
	}
	w.reports <- many
	var got *WatchResult
	for after := uint64(0); got == nil || len(got.Reports) == 0; after = got.Sequence {
		got = watch(t, s, after)
	}
	if len(got.Reports) != maxReports || got.Reports[0].Sequence != 3 || got.Reports[0].Code != "c" || got.Reports[maxReports-1].Sequence != maxReports+2 {
		t.Fatal(got.Reports)
	}
}

func TestTheHostsEventsReachBothOwnersAndOneCheckMoreIsOwed(t *testing.T) {
	ctx := context.Background()
	w := &world{}
	s := serve(t, w)
	for _, event := range []Event{Sleep, Wake, Network, Sample, Sample} {
		if _, err := s.Signal(ctx, SignalCommand{Event: event}); err != nil {
			t.Fatal(err)
		}
	}
	expect(t, w, "suspended", "suspend", "resumed", "wake")
	s.mu.lock()
	checks := s.checks
	s.mu.unlock()
	if checks != 2 {
		t.Fatal(checks)
	}
	// Both end, and the timer then asks for the next.
	w.reports <- nil
	w.reports <- nil
	for {
		select {
		case w.times <- time.Time{}:
		case w.reports <- []capability.ConnectionReport{{Code: "x"}}:
			return
		}
	}
}
