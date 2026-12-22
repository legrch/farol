package relay

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestObserveReadsOnlyTheRetainedAttemptOfThisTurn(t *testing.T) {
	w := newWorld(t)
	w.published = "memory_only"
	s := w.service()
	if _, err := s.Mutate(context.Background(), mutateCommand(w, "call")); err == nil {
		t.Fatal("memory result settled")
	}
	w.trace = nil
	out, err := s.Observe(context.Background(), ObserveQuery{Handle: "handle", CallID: "call"})
	if err != nil || out.Operation == nil || !slices.Equal(w.trace, []string{"select", "observe"}) {
		t.Fatal(err, w.trace)
	}
	if _, publication := out.Outcome.Published(); publication != "memory_only" {
		t.Fatal(publication)
	}
	for _, q := range []ObserveQuery{{"other", "call"}, {"handle", "other"}} {
		if _, err := s.Observe(context.Background(), q); !errors.Is(err, errUnavailable) {
			t.Fatal(q, err)
		}
	}
	w.binding.TurnID = "next"
	if _, err := s.Observe(context.Background(), ObserveQuery{Handle: "handle", CallID: "call"}); !errors.Is(err, errUnavailable) {
		t.Fatal("another turn", err)
	}
	w.binding.TurnID = "turn"
	failure := errors.New("failure")
	w.observeErr = failure
	if _, err := s.Observe(context.Background(), ObserveQuery{Handle: "handle", CallID: "call"}); err != failure {
		t.Fatal(err)
	}
	w.selectErr = failure
	if _, err := s.Observe(context.Background(), ObserveQuery{Handle: "handle", CallID: "call"}); err != failure {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Observe(cancelled, ObserveQuery{}); !errors.Is(err, errInvalid) {
		t.Fatal(err)
	}
}

func TestRetainedIgnoresACallThatNeverReachedAnAttempt(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	s.calls[key{"handle", "read"}] = &record{}
	if s.retained(key{"handle", "read"}, w.binding) != nil || w.table.held {
		t.Fatal("reserved call observed")
	}
}
