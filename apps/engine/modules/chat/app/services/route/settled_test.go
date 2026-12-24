package route

import (
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// order records the ports in the order a settlement calls them.
func (w *world) order(names ...string) *[]string {
	var seen []string
	var note func(name string) func()
	note = func(name string) func() {
		return func() {
			seen = append(seen, name)
			w.at[name] = note(name)
		}
	}
	for _, name := range names {
		w.at[name] = note(name)
	}
	return &seen
}

func TestSettleReleasesThenWritesTheTaskAndAnswersTheAcknowledgement(t *testing.T) {
	w := newWorld(t)
	seen := w.order("records.release", "tasks.settle")
	r := w.sent("t", "a")
	if settled := w.answer(r); *settled != (SettleResult{Host: turn.HostCompleted, Acknowledge: true}) {
		t.Fatal(settled)
	}
	if !slices.Equal(*seen, []string{"tasks.settle"}) || !w.records.has(keyOf("t", "a")) || w.tasks.wrote("t") != "idle" {
		t.Fatal(*seen, w.tasks.wrote("t"))
	}
	*seen = nil
	unsent := w.started("t", "b")
	if settled := w.settle(unsent, turn.PageNotSubmitted); settled.Host != turn.HostFailed || settled.Code != turn.ResultInvalid ||
		settled.Acknowledge {
		t.Fatal(settled)
	}
	if !slices.Equal(*seen, []string{"records.release", "tasks.settle"}) || w.records.has(keyOf("t", "b")) ||
		w.tasks.wrote("t") != "idle,idle" {
		t.Fatal(*seen, w.tasks.wrote("t"))
	}
	if w.clock.armed() != 0 || len(w.service.turns) != 0 || w.service.running != 0 || len(w.service.writes) != 0 {
		t.Fatal("an expiry was left armed", w.clock.armed())
	}
}

// Neither a release nor a registry write that fails changes what the host hears.
func TestSettleKeepsTheAnswerWhenAWriteFails(t *testing.T) {
	for _, release := range []repo.TurnRelease{repo.ReleaseUnknown, repo.ReleaseUnavailable} {
		for _, outcome := range []peer.TaskOutcome{peer.TaskRefused, peer.TaskUnreadable} {
			w := newWorld(t)
			w.records.release, w.tasks.answers["settle"] = release, peer.TaskAnswer{Outcome: outcome}
			r := w.started("t", "a")
			if settled := w.settle(r, turn.PageNotSubmitted); settled.Code != turn.ResultInvalid || settled.Acknowledge {
				t.Fatal(release, outcome, settled)
			}
			if w.log.all() != "route turn record was not released;route task settlement was not written" {
				t.Fatal(w.log.all())
			}
			// The record that stayed refuses the repeat.
			again := w.receive("t", "a")
			if _, err := w.service.Admit(ctx, AdmitCommand{again.Turn, intent}); !errors.Is(err, turn.AlreadySubmitted) {
				t.Fatal(err)
			}
		}
	}
}

func TestSettleTakesARunningPageOnce(t *testing.T) {
	w := newWorld(t)
	got := w.begun("t", "a")
	for _, id := range []turn.ID{got.Turn, 99} {
		if _, err := w.service.Settle(ctx, SettleCommand{Turn: id}); !errors.Is(err, turn.TurnState) {
			t.Fatal(err)
		}
	}
	r := w.started("u", "a")
	w.settle(r, turn.PageUnknown)
	if _, err := w.service.Settle(ctx, SettleCommand{Turn: r.id}); !errors.Is(err, turn.TurnState) || w.tasks.wrote("u") != "outcome_unknown" {
		t.Fatal(err, w.tasks.wrote("u"))
	}
}

// A proven Stop already decided the task: the registry still gets the settled
// turn and keeps the Cancel.
func TestSettleGivesTheRegistryATurnItLeavesUntouched(t *testing.T) {
	w := newWorld(t)
	r := w.started("t", "a")
	w.cancel("t", r.epoch)
	w.settle(r, turn.PageNotSubmitted)
	want := []string{"begin t 1", "launch t 1", "start t 1", "finish t 1 cancelled", "settle t 1 outcome_unknown"}
	if !slices.Equal(w.tasks.seen(), want) || w.tasks.wrote("t") != "cancelled" {
		t.Fatal(w.tasks.seen(), w.tasks.wrote("t"))
	}
}

// Without the Cancel on record, the safe word for the task is unknown.
func TestSettleAfterAnUnwrittenStopLeavesTheTaskUnknown(t *testing.T) {
	w := newWorld(t)
	w.tasks.answers["finish"] = peer.TaskAnswer{Outcome: peer.TaskRefused}
	r := w.started("t", "a")
	if stop := w.cancel("t", r.epoch); stop != turn.StopCancelled {
		t.Fatal(stop)
	}
	w.settle(r, turn.PageNotSubmitted)
	if w.tasks.wrote("t") != "outcome_unknown" || w.records.has(keyOf("t", "a")) {
		t.Fatal(w.tasks.wrote("t"))
	}
}
