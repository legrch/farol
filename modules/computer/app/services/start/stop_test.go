package start

import (
	"context"
	"slices"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
)

func TestAStopIsConfirmedOnlyWhenEveryStepAnswered(t *testing.T) {
	// The closing is announced before the durable Stop and taken back where the
	// stop failed.
	whole := []string{"original-stop", "closing", "begin-stop", "wait-stop", "tunnel-stop", "close-session",
		"confirm-stop"}
	failed := func(calls []string) []string { return append(slices.Clone(calls), "closing-back") }
	for _, c := range []struct {
		fails   string
		stopped bool
		calls   []string
	}{
		{"", true, whole},
		{"begin-stop", false, []string{"original-stop", "closing", "begin-stop", "tunnel-stop", "close-session", "closing-back"}},
		{"wait-stop", false, failed(whole[:6])},
		{"tunnel-stop", false, failed(whole[:6])},
		{"close-session", false, failed(whole[:6])},
		{"confirm-stop", false, failed(whole)},
		{"original-stop", false, whole[:1]},
	} {
		w, s := newWorld(t, "ready")
		if c.fails != "" {
			w.answers[c.fails] = "fail"
		}
		// A ledger that restricts, or cannot be read, leaves everything untouched.
		want := haltUnconfirmed
		if c.stopped {
			want = haltConfirmed
		} else if c.fails == "original-stop" {
			want = haltUntouched
		}
		if _, end := s.halt(context.Background(), new(capability.StartRevision)); end != want || !slices.Equal(w.calls(), c.calls) {
			t.Fatal(c.fails, end, w.calls())
		}
	}
}

func TestAFreshSessionClosesOnlyItsOwnSession(t *testing.T) {
	for running, want := range map[bool][]string{
		false: {"original-stop", "close-session"},
		true:  {"original-stop", "closing", "begin-stop", "wait-stop", "tunnel-stop", "close-session", "confirm-stop"},
	} {
		w, s := newWorld(t, "ready")
		w.fresh, w.running = true, running
		if _, end := s.halt(context.Background(), new(capability.StartRevision)); end != haltConfirmed || !slices.Equal(w.calls(), want) {
			t.Fatal(running, w.calls())
		}
	}
}

// A Stop that nobody confirmed restricts every start but a repair, which
// confirms it: the fresh session's short way is closed until then.
func TestAStopNobodyConfirmedRestrictsAPlainStart(t *testing.T) {
	for _, fresh := range []bool{false, true} {
		w, s := newWorld(t, "ready")
		w.running, w.fresh = true, fresh
		w.answers["wait-stop"] = "fail"
		repair := run(t, s, StartCommand{Repair: true})
		if repair.Code != string(connector.RefusedStopUnconfirmed) || w.running || w.binding != nil {
			t.Fatal(fresh, repair.Code, w.calls())
		}
		clear(w.answers)
		for _, command := range []StartCommand{{}, {Resume: true}} {
			w.events = nil
			next := run(t, w.service(), command)
			if next.Status != Refused || next.Code != string(connector.RefusedStopUnconfirmed) ||
				!slices.Equal(w.calls(), []string{"original-stop"}) {
				t.Fatal(fresh, next.Status, next.Code, w.calls())
			}
		}
		w.events = nil
		if again := run(t, s, StartCommand{Repair: true}); again.Status != Done || !w.called("confirm-stop") {
			t.Fatal(fresh, again.Status, again.Code, w.calls())
		}
	}
	w, s := newWorld(t, "stopped")
	w.answers["unconfirmed"] = "unreadable"
	if next := run(t, s, StartCommand{}); next.Code != string(connector.RefusedStopUnconfirmed) || w.called("open") {
		t.Fatal(next.Code, w.calls())
	}
}
