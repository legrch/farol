package route

import (
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// The record of a turn that reached no page is released before the host hears
// the end; a page that runs keeps its thread and its record.
func TestAnExpiredTurnIsReleasedOnlyWhenNoPageCouldSend(t *testing.T) {
	w := newWorld(t)
	waiting := w.admitted("t", "a")
	r := w.sent("u", "a")
	call, _ := w.call(r, "one")
	w.host.told = func(ending turn.Ending) {
		if ending.Release && w.records.has(keyOf("t", "a")) {
			t.Error("told before the release")
		}
	}
	w.clock.advance(turn.Lifetime)
	want := []turn.Ending{
		{Turn: waiting.Turn, Round: waiting.Round, Code: turn.TurnExpired, Release: true},
		{Turn: r.id, Round: r.round, Code: turn.TurnExpired, Call: call.CallID},
	}
	got := w.host.endings()
	slices.SortFunc(got, func(a, b turn.Ending) int { return int(a.Turn) - int(b.Turn) })
	if !slices.Equal(got, want) {
		t.Fatal(got)
	}
	held, _ := w.service.Inspect(ctx, InspectQuery{"u"})
	if w.records.has(keyOf("t", "a")) || !w.records.has(keyOf("u", "a")) || held.Active != 0 || !held.Held ||
		w.clock.armed() != 0 || w.service.running != 0 {
		t.Fatal(held, w.clock.armed())
	}
	if settled := w.settle(r, turn.PageCompleted); settled.Host != turn.HostNothing || len(w.service.turns) != 0 {
		t.Fatal(settled)
	}
}

func TestLostTakesOnlyTheOpenResponse(t *testing.T) {
	w := newWorld(t)
	r := w.sent("t", "a")
	call, _ := w.call(r, "one")
	for _, command := range []LostCommand{{r.id, r.round + 100}, {99, 0}} {
		if lost, err := w.service.Lost(ctx, command); err != nil || *lost != (LostResult{}) {
			t.Fatal(command, lost, err)
		}
	}
	lost, err := w.service.Lost(ctx, LostCommand{r.id, r.round})
	if err != nil || *lost != (LostResult{true, turn.HostLost, call.CallID}) {
		t.Fatal(lost, err)
	}
	// The caller said it: the Host port is for what the owner decides.
	if len(w.host.endings()) != 0 || w.clock.armed() != 0 || w.active() != 0 || !w.records.has(keyOf("t", "a")) {
		t.Fatal(w.host.endings(), w.clock.armed())
	}
	admitted := w.admitted("u", "a")
	if _, err := w.service.Lost(ctx, LostCommand{admitted.Turn, admitted.Round}); err != nil || w.records.has(keyOf("u", "a")) ||
		w.service.turns[admitted.Turn] != nil || w.clock.armed() != 0 {
		t.Fatal(err)
	}
}

// Once a response is finished nothing about it can be lost: the report that
// comes late leaves the turn, and its continuation is accepted.
func TestLostAfterFinishChangesNothing(t *testing.T) {
	w := newWorld(t)
	r := w.sent("t", "a")
	call, _ := w.call(r, "one")
	w.service.Finish(ctx, FinishCommand{r.id, r.round})
	for _, round := range []turn.RoundID{r.round, 0} {
		if lost, err := w.service.Lost(ctx, LostCommand{r.id, round}); err != nil || *lost != (LostResult{}) {
			t.Fatal(round, lost, err)
		}
	}
	reply, err := w.service.Output(ctx, OutputCommand{r.id, replay("t", "a", [2]string{call.CallID, "one"})})
	if err != nil || w.active() != 1 {
		t.Fatal(reply, err)
	}
	if lost, _ := w.service.Lost(ctx, LostCommand{r.id, reply.Round}); !lost.Ended {
		t.Fatal("the continuation's response could not be lost")
	}
}
