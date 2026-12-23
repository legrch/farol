package start

import (
	"context"
	"testing"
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
	if got := state(t, s); got != (StateResult{}) {
		t.Fatalf("%+v", got)
	}
	var during StateResult
	w.hooks["open"] = func() { during = state(t, s) }
	if outcome := run(t, s, StartCommand{}); outcome.Status != Done {
		t.Fatal(outcome.Code)
	}
	if during != (StateResult{Starting: true}) || state(t, s) != (StateResult{Running: true}) {
		t.Fatalf("%+v %+v", during, state(t, s))
	}
	w.unresolved = true
	if got := state(t, s); !got.Unresolved {
		t.Fatalf("%+v", got)
	}
}

// A runtime which nothing could record stays open in this process.
func TestARuntimeThatCouldNotBeRecordedIsUnresolved(t *testing.T) {
	_, s := newWorld(t, "stopped")
	s.lose()
	if got := state(t, s); !got.Unresolved || got.Running || got.Starting {
		t.Fatalf("%+v", got)
	}
}
