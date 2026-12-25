package route

import (
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestStartLaunchesBeforeAnySend(t *testing.T) {
	w := newWorld(t)
	got := w.begun("t", "a")
	w.at["tasks.launch"] = func() {
		if permit := w.grant(running{id: got.Turn, epoch: 1}).Permit; permit != turn.DeniedEnded {
			t.Error("granted before the launch was proven", permit)
		}
		if _, err := w.service.Start(ctx, StartCommand{got.Turn}); !errors.Is(err, turn.TurnState) {
			t.Error("launched twice", err)
		}
		if _, err := w.service.Settle(ctx, SettleCommand{Turn: got.Turn}); !errors.Is(err, turn.TurnState) {
			t.Error("settled before its page", err)
		}
	}
	launched, err := w.service.Start(ctx, StartCommand{got.Turn})
	if err != nil || launched.Epoch != 1 || w.grant(running{id: got.Turn, epoch: 1}).Permit != turn.Granted {
		t.Fatal(launched, err)
	}
	if !slices.Equal(w.tasks.seen(), []string{"begin t 1", "launch t 1"}) {
		t.Fatal(w.tasks.seen())
	}
}

// A launch that is refused or unproven ends the turn as one that submitted
// nothing: the record is released and the task is left idle.
func TestStartThatIsNotProvenEndsTheTurn(t *testing.T) {
	for _, test := range []struct {
		given peer.TaskAnswer
		code  turn.Code
	}{
		{peer.TaskAnswer{Outcome: peer.TaskRefused, Code: "TASK_STATE_UNAVAILABLE"}, "TASK_STATE_UNAVAILABLE"},
		{peer.TaskAnswer{Outcome: peer.TaskRefused}, turn.TurnState},
		{peer.TaskAnswer{Outcome: peer.TaskUnreadable}, turn.StateUnknown},
		{peer.TaskAnswer{}, turn.StateUnknown},
	} {
		w := newWorld(t)
		w.tasks.answers["launch"] = test.given
		got := w.begun("t", "a")
		if _, err := w.service.Start(ctx, StartCommand{got.Turn}); !errors.Is(err, test.code) ||
			errors.Is(err, ErrUnproven) != (test.given.Outcome != peer.TaskRefused) {
			t.Fatal(test.given, err)
		}
		if !slices.Equal(w.tasks.seen(), []string{"begin t 1", "launch t 1", "settle t 1 idle"}) || w.tasks.wrote("t") != "idle" {
			t.Fatal(test.given, w.tasks.seen(), w.tasks.wrote("t"))
		}
		if w.records.has(keyOf("t", "a")) || w.active() != 0 || w.clock.armed() != 0 || len(w.service.turns) != 0 ||
			w.log.all() != "route task launch was not proven" {
			t.Fatal(test.given, "kept", w.log.all())
		}
		if permit := w.grant(running{id: got.Turn, epoch: 1}).Permit; permit != turn.DeniedEnded {
			t.Fatal(test.given, permit)
		}
	}
}

// A refused launch is unproven when what ended the turn may not be as it says.
func TestARefusedLaunchIsUnprovenWhenItsEndIs(t *testing.T) {
	for name, fail := range map[string]func(*world){
		"the settlement": func(w *world) { w.tasks.answers["settle"] = peer.TaskAnswer{Outcome: peer.TaskUnreadable} },
		"no answer":      func(w *world) { w.tasks.answers["settle"] = peer.TaskAnswer{} },
		"the record":     func(w *world) { w.records.release = repo.ReleaseUnknown },
	} {
		w := newWorld(t)
		w.tasks.answers["launch"] = peer.TaskAnswer{Outcome: peer.TaskRefused}
		got := w.begun("t", "a")
		fail(w)
		if _, err := w.service.Start(ctx, StartCommand{got.Turn}); !errors.Is(err, turn.TurnState) || !errors.Is(err, ErrUnproven) {
			t.Fatal(name, err)
		}
	}
}

// The record is released and the task Begin admitted is left idle.
func TestRefuseEndsABegunTurnAndSettlesItsTaskIdle(t *testing.T) {
	w := newWorld(t)
	got := w.begun("t", "a")
	if _, err := w.service.Refuse(ctx, RefuseCommand{got.Turn, ""}); !errors.Is(err, turn.TurnState) {
		t.Fatal("refused without a word", err)
	}
	refused, err := w.service.Refuse(ctx, RefuseCommand{got.Turn, "TASK_SURFACE_UNREACHABLE"})
	if err != nil || *refused != (RefuseResult{turn.HostFailed, "TASK_SURFACE_UNREACHABLE"}) {
		t.Fatal(refused, err)
	}
	if !slices.Equal(w.tasks.seen(), []string{"begin t 1", "settle t 1 idle"}) || w.records.has(keyOf("t", "a")) || w.active() != 0 || w.clock.armed() != 0 {
		t.Fatal(w.tasks.seen(), w.active())
	}
	if _, err := w.service.Refuse(ctx, RefuseCommand{got.Turn, "TASK_SURFACE_UNREACHABLE"}); !errors.Is(err, turn.TurnState) {
		t.Fatal("refused twice", err)
	}
	other := w.started("u", "a")
	if _, err := w.service.Refuse(ctx, RefuseCommand{other.id, "X"}); !errors.Is(err, turn.TurnState) || !w.records.has(keyOf("u", "a")) {
		t.Fatal("refused a running page", err)
	}
}

// The host's answer does not wait for a proven write: a settlement the registry
// did not save is owed, and the next turn sends it first.
func TestRefuseOwesASettlementThatWasNotSaved(t *testing.T) {
	w := newWorld(t)
	w.tasks.answers["settle"] = unstored
	got := w.begun("t", "a")
	refused, err := w.service.Refuse(ctx, RefuseCommand{got.Turn, "TASK_ROUTE_BUSY"})
	if err != nil || *refused != (RefuseResult{turn.HostFailed, "TASK_ROUTE_BUSY"}) || w.tasks.wrote("t") != "" {
		t.Fatal(refused, err, w.tasks.wrote("t"))
	}
	delete(w.tasks.answers, "settle")
	w.begun("t", "b")
	want := []string{"begin t 1", "settle t 1 idle", "settle t 1 idle", "begin t 2"}
	if !slices.Equal(w.tasks.seen(), want) || w.tasks.wrote("t") != "idle" {
		t.Fatal(w.tasks.seen(), w.tasks.wrote("t"))
	}
}

// A host that was lost leaves nothing for a refusal to tell it.
func TestRefuseAfterALostHostTellsNothing(t *testing.T) {
	w := newWorld(t)
	got := w.begun("t", "a")
	if _, err := w.service.Lost(ctx, LostCommand{got.Turn, got.Round}); err != nil {
		t.Fatal(err)
	}
	refused, err := w.service.Refuse(ctx, RefuseCommand{got.Turn, "TASK_ROUTE_BUSY"})
	if err != nil || *refused != (RefuseResult{}) || w.records.has(keyOf("t", "a")) {
		t.Fatal(refused, err)
	}
}
