package start

import (
	"context"
	"slices"
	"testing"
)

func TestAStopIsConfirmedOnlyWhenEveryStepAnswered(t *testing.T) {
	whole := []string{"original-stop", "begin-stop", "wait-stop", "tunnel-stop", "close-session", "confirm-stop"}
	for _, c := range []struct {
		fails   string
		stopped bool
		calls   []string
	}{
		{"", true, whole},
		{"begin-stop", false, []string{"original-stop", "begin-stop", "close-session"}},
		{"wait-stop", false, whole[:5]},
		{"tunnel-stop", false, whole[:5]},
		{"close-session", false, whole[:5]},
		{"confirm-stop", false, whole},
		{"original-stop", false, whole[:1]},
	} {
		w, s := newWorld(t, "ready")
		if c.fails != "" {
			w.answers[c.fails] = "fail"
		}
		if _, stopped := s.halt(context.Background()); stopped != c.stopped || !slices.Equal(w.calls(), c.calls) {
			t.Fatal(c.fails, stopped, w.calls())
		}
	}
}

func TestAFreshSessionClosesOnlyItsOwnSession(t *testing.T) {
	for running, want := range map[bool][]string{
		false: {"original-stop", "close-session"},
		true:  {"original-stop", "begin-stop", "wait-stop", "tunnel-stop", "close-session", "confirm-stop"},
	} {
		w, s := newWorld(t, "ready")
		w.fresh, w.running = true, running
		if _, stopped := s.halt(context.Background()); !stopped || !slices.Equal(w.calls(), want) {
			t.Fatal(running, w.calls())
		}
	}
}
