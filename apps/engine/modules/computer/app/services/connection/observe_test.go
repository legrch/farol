package connection

import (
	"context"
	"testing"
	"time"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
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
	w.set(func() { w.state = connector.Process{Running: true, Runtime: "r"} })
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
	bound := connector.Session{Binding: wire.Binding{RuntimeID: "r"}, Open: true}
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
