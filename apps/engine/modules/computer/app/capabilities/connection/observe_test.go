package connection

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

func watch(t *testing.T, s *Capability, after uint64) *WatchResult {
	t.Helper()
	got := s.Watch(context.Background(), after)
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
	if same := s.Watch(waiting, 1); same.Sequence != 1 {
		t.Fatal(same)
	}
	// A tunnel that comes by itself tells nobody: the next look finds it.
	next := make(chan *WatchResult, 1)
	go func() {
		got := s.Watch(context.Background(), 1)
		next <- got
	}()
	w.times <- time.Time{}
	w.set(func() {
		w.state = connector.Process{
			Running: true,
			Runtime: "r",
		}
	})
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
	bound := connector.Session{
		Binding: identity.Binding{RuntimeID: "r"},
		Open:    true,
	}
	for want, session := range []connector.Session{bound, {Binding: bound.Binding, Ended: connector.EndedByLoss}} {
		w.set(func() { w.state.Session = session })
		if got := watch(t, s, uint64(want)+2); got.Sequence != uint64(want)+3 || got.Session != session {
			t.Fatal(got)
		}
	}
	w.set(func() { w.busy = true })
	s.Moved()
	if got := watch(t, s, 4); got.Sequence != 5 || !got.Busy {
		t.Fatal(got)
	}
	w.set(func() { w.restoring = true })
	s.Moved()
	if got := watch(t, s, 5); got.Sequence != 6 || !got.Restoring {
		t.Fatal(got)
	}
	// A recovery gives the connection back too, whatever the resume says.
	w.set(func() { w.restoring, w.state.Recovering = false, true })
	s.Moved()
	if got := watch(t, s, 6); got.Sequence != 7 || !got.Restoring {
		t.Fatal(got)
	}
}

func TestOnlyTheLastJobEndsTheService(t *testing.T) {
	s := &Capability{
		jobs:  2,
		ended: make(chan struct{}),
		mu:    gate.New(),
	}
	s.leave()
	select {
	case <-s.ended:
		t.Fatal("a job is still running")
	default:
	}
	s.leave()
	select {
	case <-s.ended:
	default:
		t.Fatal("the last job left the service open")
	}
}
