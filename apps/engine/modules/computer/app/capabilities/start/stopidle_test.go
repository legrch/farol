package start

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// idleStop is what one Stop of an idle connector answered.
type idleStop struct {
	Asked     bool
	Confirmed bool
}

func stoppedIdle(t *testing.T, s *Capability) idleStop {
	t.Helper()
	asked, err := s.StopIdle(context.Background())
	if err != nil && !errors.Is(err, errStopUnconfirmed) {
		t.Fatal(err)
	}
	return idleStop{asked, asked && err == nil}
}

func TestTheStopOfAnIdleConnectorAsksOnlyWhereNothingRestricts(t *testing.T) {
	for name, given := range map[string]func(*world){
		"without the reservation": func(w *world) { w.reserved = false },
		"without its owner":       func(w *world) { w.reserved, w.ownerless = false, true },
		"an original stop":        func(w *world) { w.answers["original-stop"] = "restricted" },
		"an unread journal":       func(w *world) { w.answers["original-stop"] = "fail" },
		"a tunnel that runs":      func(w *world) { w.running = true },
	} {
		w, s := newWorld(t, "ready")
		w.reserved = true
		given(w)
		if got := stoppedIdle(t, s); got.Asked || got.Confirmed || w.called("begin-stop") {
			t.Fatal(name, got, w.calls())
		}
	}
	w, s := newWorld(t, "ready")
	w.reserved = true
	if got := stoppedIdle(t, s); !got.Asked || !got.Confirmed ||
		!slices.Equal(w.calls(), []string{"original-stop", "begin-stop", "confirm-stop"}) {
		t.Fatal(got, w.calls())
	}
}

// One that is not confirmed is remembered as a halt's is, and a later confirmed
// one does not clear what only a halt ends.
func TestAnUnconfirmedIdleStopIsNotForgotten(t *testing.T) {
	for _, fails := range []string{"begin-stop", "confirm-stop"} {
		w, s := newWorld(t, "stopped")
		w.reserved, w.answers[fails] = true, "fail"
		if got := stoppedIdle(t, s); !got.Asked || got.Confirmed {
			t.Fatal(fails, got, w.calls())
		}
		clear(w.answers)
		if got := stoppedIdle(t, s); !got.Confirmed {
			t.Fatal(fails, got, w.calls())
		}
		w.reserved = false
		if next := run(t, s, connector.StartByOwner); next.Code != string(domain.ErrConnectorStopUnconfirmed) || w.called("open") {
			t.Fatal(fails, next.Status, next.Code, w.calls())
		}
	}
}
