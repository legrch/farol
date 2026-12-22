package route

import (
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/modules/chat/app/ports/peer"
	"github.com/legrch/farol/modules/chat/domain/turn"
)

func TestBeginNumbersTheTurnAndNamesItsAdmission(t *testing.T) {
	w := newWorld(t)
	got := w.admitted("t", "a")
	begun, err := w.service.Begin(ctx, BeginCommand{got.Turn})
	if err != nil || *begun != (BeginResult{Epoch: 1, Admission: "task-t"}) {
		t.Fatal(begun, err)
	}
	if !slices.Equal(w.tasks.seen(), []string{"begin t 1"}) {
		t.Fatal(w.tasks.seen())
	}
	if _, err := w.service.Begin(ctx, BeginCommand{got.Turn}); !errors.Is(err, turn.TurnState) || len(w.tasks.seen()) != 1 {
		t.Fatal("begun twice", err)
	}
}

// A refusal of the registry and an unproven begin both refuse the turn and
// release its record, since nothing was sent. Only the unproven one asks the
// registry to settle that epoch.
func TestBeginRefusedOrUnprovenRefusesTheTurn(t *testing.T) {
	for _, test := range []struct {
		name  string
		given peer.TaskAnswer
		code  turn.Code
		calls []string
		task  string
		log   string
	}{
		{"refused", peer.TaskAnswer{Outcome: peer.TaskRefused, Code: "TASK_CAPACITY_REACHED"}, "TASK_CAPACITY_REACHED",
			[]string{"begin t 1"}, "", ""},
		{"refused without a word", peer.TaskAnswer{Outcome: peer.TaskRefused}, turn.TurnState, []string{"begin t 1"}, "", ""},
		{"unproven", peer.TaskAnswer{Outcome: peer.TaskUnreadable}, turn.StateUnknown,
			[]string{"begin t 1", "settle t 1 idle"}, "idle", "route task begin was not proven"},
		{"unproven with a word", peer.TaskAnswer{Outcome: peer.TaskUnreadable, Code: "TASK_STATE_UNAVAILABLE"},
			"TASK_STATE_UNAVAILABLE", []string{"begin t 1", "settle t 1 idle"}, "idle", "route task begin was not proven"},
		{"no answer", peer.TaskAnswer{}, turn.StateUnknown,
			[]string{"begin t 1", "settle t 1 idle"}, "idle", "route task begin was not proven"},
	} {
		w := newWorld(t)
		w.tasks.answers["begin"] = test.given
		got := w.admitted("t", "a")
		key := keyOf("t", "a")
		w.at["records.release"] = func() {
			if !w.records.has(key) {
				t.Error("released twice")
			}
		}
		if _, err := w.service.Begin(ctx, BeginCommand{got.Turn}); !errors.Is(err, test.code) {
			t.Fatal(test.name, err)
		}
		if !slices.Equal(w.tasks.seen(), test.calls) || w.tasks.wrote("t") != test.task || w.log.all() != test.log {
			t.Fatal(test.name, w.tasks.seen(), w.tasks.wrote("t"), w.log.all())
		}
		if w.records.has(key) || w.active() != 0 || w.clock.armed() != 0 || len(w.service.turns) != 0 {
			t.Fatal(test.name, "kept")
		}
		if _, err := w.service.Start(ctx, StartCommand{got.Turn}); !errors.Is(err, turn.TurnState) {
			t.Fatal(test.name, "launched without a proven begin", err)
		}
	}
}

// Without the admission's name there is nothing a settlement could reach.
func TestBeginUnprovenWithoutAnAdmissionSettlesNothing(t *testing.T) {
	w := newWorld(t)
	w.tasks.nameless, w.tasks.answers["begin"] = true, peer.TaskAnswer{Outcome: peer.TaskUnreadable}
	got := w.admitted("t", "a")
	if _, err := w.service.Begin(ctx, BeginCommand{got.Turn}); !errors.Is(err, turn.StateUnknown) {
		t.Fatal(err)
	}
	if !slices.Equal(w.tasks.seen(), []string{"begin t 1"}) || w.records.has(keyOf("t", "a")) ||
		w.log.all() != "route task begin was not proven" {
		t.Fatal(w.tasks.seen(), w.log.all())
	}
}

func TestBeginOfABusyThreadReleasesTheRecord(t *testing.T) {
	w := newWorld(t)
	w.started("t", "a")
	got := w.admitted("t", "b")
	if _, err := w.service.Begin(ctx, BeginCommand{got.Turn}); !errors.Is(err, turn.ThreadBusy) {
		t.Fatal(err)
	}
	if w.records.has(keyOf("t", "b")) || !w.records.has(keyOf("t", "a")) || len(w.tasks.seen()) != 2 ||
		w.active() != 1 || w.clock.armed() != 1 {
		t.Fatal(w.tasks.seen(), w.active())
	}
}
