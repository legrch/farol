package start

import (
	"context"
	"testing"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func state(t *testing.T, s *Service) StateResult {
	t.Helper()
	result, err := s.State(context.Background(), StateQuery{})
	if err != nil {
		t.Fatal(err)
	}
	return *result
}

func TestStateSaysWhatIsUnderWayAndWhatIsOpen(t *testing.T) {
	w, s := newWorld(t, "stopped")
	w.binding = nil
	if got := state(t, s); got != (StateResult{}) {
		t.Fatalf("%+v", got)
	}
	var during StateResult
	w.hooks["open"] = func() { during = state(t, s) }
	if outcome := run(t, s, StartCommand{}); outcome.Status != Done {
		t.Fatal(outcome.Code)
	}
	session := connector.Session{Binding: *w.binding, Open: true}
	if during != (StateResult{Starting: true}) || state(t, s) != (StateResult{Running: true, Session: session}) {
		t.Fatalf("%+v %+v", during, state(t, s))
	}
	w.unresolved = true
	if got := state(t, s); !got.Unresolved || got.Unrecorded {
		t.Fatalf("%+v", got)
	}
}

// A connector that goes while it is looked at is never told with the session of
// another moment.
func TestASessionIsToldWithItsOwnTunnelAlone(t *testing.T) {
	w, s := newWorld(t, "stopped")
	w.running = true
	old := *w.binding
	next := old
	next.RuntimeID = "next"
	looks := 0
	w.hooks["tunnel-state"] = func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		switch looks++; looks {
		case 1:
			w.running, w.binding, w.ended = false, nil, connector.Session{Binding: old, Ended: connector.EndedByLoss}
		case 2, 3:
			w.running, w.binding = true, &next
		}
	}
	if got := state(t, s); got != (StateResult{Running: true, Session: connector.Session{Binding: next, Open: true}}) {
		t.Fatalf("%+v", got)
	}
}

// Every way to stop the connector says why it closed the session.
func TestASessionKeepsWhyItEnded(t *testing.T) {
	ctx := context.Background()
	for want, end := range map[connector.SessionEnd]func(*world, *Service){
		connector.EndedByOwner:  func(_ *world, s *Service) { stop(t, s, ctx, StopCommand{Owner: true}) },
		connector.EndedByUpdate: func(_ *world, s *Service) { stop(t, s, ctx, StopCommand{Update: true}) },
		connector.EndedByQuit:   func(_ *world, s *Service) { stop(t, s, ctx, StopCommand{}) },
		connector.EndedByChange: func(w *world, s *Service) {
			w.reserved, w.claimed = true, true
			if result, err := s.Drain(ctx, DrainCommand{}); err != nil || result.Status != Done {
				t.Fatal(result, err)
			}
		},
	} {
		w, s := newWorld(t, "stopped")
		w.running = true
		binding := *w.binding
		end(w, s)
		if got := state(t, s); got != (StateResult{Session: connector.Session{Binding: binding, Ended: want}}) {
			t.Fatalf("%s: %+v", want, got)
		}
	}
}

// A recovery closes the session of the lost transport as lost before it opens
// the next one, and so does a start whose challenge could not be recorded.
func TestALostSessionIsToldAsLost(t *testing.T) {
	w, s, original := lost(t)
	var between StateResult
	w.hooks["open"] = func() { between = state(t, s) }
	if result := recovery(t, s, RecoverCommand{Original: original}); result.Status != Done {
		t.Fatal(result.Status, result.Code)
	}
	if want := (connector.Session{Binding: original.Binding, Ended: connector.EndedByLoss}); between.Session != want || between.Running {
		t.Fatalf("%+v", between)
	}
	if after := state(t, s); !after.Session.Open || after.Session.Binding == original.Binding || after.Session.Ended != "" {
		t.Fatalf("%+v", after)
	}

	w, s = newWorld(t, "stopped")
	w.binding = nil
	w.answers["challenge"] = "fail"
	if outcome := run(t, s, StartCommand{}); outcome.Status == Done || !w.called("close-session") {
		t.Fatal(outcome.Status, w.calls())
	}
	if got := state(t, s); got.Running || got.Session.Open || got.Session.Ended != connector.EndedByLoss {
		t.Fatalf("%+v", got)
	}
}

// A runtime which nothing could record stays open in this process.
func TestARuntimeThatCouldNotBeRecordedIsUnresolved(t *testing.T) {
	_, s := newWorld(t, "stopped")
	s.lose()
	if got := state(t, s); !got.Unresolved || !got.Unrecorded || got.Running || got.Starting {
		t.Fatalf("%+v", got)
	}
}
