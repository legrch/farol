package route

import (
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Only a record proven written admits. No other turn reaches the task registry
// or gets a Send.
func TestAdmitRefusesEveryRecordNotProvenWritten(t *testing.T) {
	for answer, want := range map[repo.TurnAdmission]turn.Code{
		repo.TurnReplayed:    turn.AlreadySubmitted,
		repo.TurnConflict:    turn.IntentConflict,
		repo.TurnUnknown:     turn.StateUnknown,
		repo.TurnUnavailable: turn.JournalUnavailable,
		"":                   turn.StateUnknown,
		"Admitted":           turn.StateUnknown,
	} {
		w := newWorld(t)
		w.records.forced, w.records.admit = true, answer
		got := w.receive("t", "a")
		// Only a record that is not proven either way leaves the refusal unproven.
		proven := answer == repo.TurnReplayed || answer == repo.TurnConflict || answer == repo.TurnUnavailable
		if _, err := w.service.Admit(ctx, AdmitCommand{got.Turn, intent}); !errors.Is(err, want) || errors.Is(err, ErrUnproven) == proven {
			t.Fatal(answer, err)
		}
		if _, err := w.service.Begin(ctx, BeginCommand{got.Turn}); !errors.Is(err, turn.TurnState) {
			t.Fatal(answer, "begun", err)
		}
		if permit := w.grant(running{id: got.Turn, epoch: 1}).Permit; permit != turn.DeniedEnded {
			t.Fatal(answer, "granted", permit)
		}
		if len(w.tasks.seen()) != 0 || len(w.records.released) != 0 || w.active() != 0 || w.clock.armed() != 0 ||
			len(w.service.turns) != 0 || w.service.running != 0 {
			t.Fatal(answer, w.tasks.seen(), w.records.released, w.active(), w.clock.armed())
		}
	}
}

func TestReceiveAndAbandonHoldAndFreeASlot(t *testing.T) {
	w := newWorld(t)
	first := w.receive("t", "a")
	if held, _ := w.service.Inspect(ctx, InspectQuery{"t"}); !held.Held || held.Active != 1 || first.Round == 0 || first.Continuation {
		t.Fatal(held, first)
	}
	if _, err := w.service.Abandon(ctx, AbandonCommand{first.Turn}); err != nil {
		t.Fatal(err)
	}
	if held, _ := w.service.Inspect(ctx, InspectQuery{"t"}); held.Held || held.Active != 0 || len(w.service.turns) != 0 {
		t.Fatal(held)
	}
	for _, id := range []turn.ID{first.Turn, 99} {
		if _, err := w.service.Abandon(ctx, AbandonCommand{id}); !errors.Is(err, turn.TurnState) {
			t.Fatal(id, err)
		}
		if _, err := w.service.Admit(ctx, AdmitCommand{id, intent}); !errors.Is(err, turn.TurnState) {
			t.Fatal(id, err)
		}
	}
	if len(w.records.kept) != 0 || len(w.records.released) != 0 {
		t.Fatal("the store was touched")
	}
	if _, err := w.service.Receive(ctx, ReceiveCommand{turn.Request{}}); !errors.Is(err, turn.TurnState) {
		t.Fatal(err)
	}
}

// Once the record is asked for, neither an abandonment nor a second admission
// may end the reservation: the record would be left behind.
func TestAdmitOwnsTheReservationWhileTheStoreIsAsked(t *testing.T) {
	w := newWorld(t)
	got := w.receive("t", "a")
	w.at["records.admit"] = func() {
		if _, err := w.service.Abandon(ctx, AbandonCommand{got.Turn}); !errors.Is(err, turn.TurnState) {
			t.Error("abandoned", err)
		}
		if _, err := w.service.Admit(ctx, AdmitCommand{got.Turn, intent}); !errors.Is(err, turn.TurnState) {
			t.Error("admitted twice", err)
		}
	}
	if _, err := w.service.Admit(ctx, AdmitCommand{got.Turn, intent}); err != nil {
		t.Fatal(err)
	}
}

// The lifetime runs from the record's admission, on the owner's clock.
func TestAdmitStartsTheLifetime(t *testing.T) {
	w := newWorld(t)
	got := w.receive("t", "a")
	w.clock.advance(turn.Lifetime)
	if w.clock.armed() != 0 || w.active() != 1 {
		t.Fatal("a reservation expired")
	}
	if _, err := w.service.Admit(ctx, AdmitCommand{got.Turn, intent}); err != nil {
		t.Fatal(err)
	}
	w.clock.advance(turn.Lifetime - 1)
	if w.active() != 1 || w.clock.armed() != 1 {
		t.Fatal("expired early")
	}
	w.clock.advance(1)
	if w.active() != 0 || w.clock.armed() != 0 || len(w.host.endings()) != 1 {
		t.Fatal("did not expire")
	}
}

// The alarm may run, and finish, before arming returns; and the lifetime may
// have passed before there is an alarm to arm. Either way the turn expires.
func TestAdmitExpiresATurnWhoseAlarmIsAlreadyDue(t *testing.T) {
	for name, arrange := range map[string]func(w *world){
		"rings while arming": func(w *world) { w.clock.rings = true },
		"passed before arming": func(w *world) {
			// The first reading is the admission's, the second the alarm's.
			w.at["clock.now"] = func() { w.at["clock.now"] = func() { w.clock.advance(turn.Lifetime) } }
		},
	} {
		w := newWorld(t)
		got := w.receive("t", "a")
		arrange(w)
		if _, err := w.service.Admit(ctx, AdmitCommand{got.Turn, intent}); err != nil {
			t.Fatal(name, err)
		}
		want := []turn.Ending{{Turn: got.Turn, Round: got.Round, Code: turn.TurnExpired, Release: true}}
		if !slices.Equal(w.host.endings(), want) || w.active() != 0 || w.records.has(keyOf("t", "a")) ||
			w.clock.armed() != 0 || len(w.service.turns) != 0 || w.service.running != 0 {
			t.Fatal(name, w.host.endings(), w.active(), w.clock.armed(), w.service.running)
		}
	}
}

// A turn that ended while its alarm was being armed keeps none, whether it was
// forgotten or, already begun, is still held for its page.
func TestAdmitKeepsNoAlarmOfATurnThatEndedMeanwhile(t *testing.T) {
	for _, begun := range []bool{false, true} {
		w := newWorld(t)
		got := w.receive("t", "a")
		w.at["clock.after"] = func() {
			if begun {
				if _, err := w.service.Begin(ctx, BeginCommand{got.Turn}); err != nil {
					t.Error("not published before the alarm", err)
				}
			}
			if lost, _ := w.service.Lost(ctx, LostCommand{got.Turn, got.Round}); !lost.Ended {
				t.Error("not published before the alarm")
			}
		}
		if _, err := w.service.Admit(ctx, AdmitCommand{got.Turn, intent}); err != nil {
			t.Fatal(begun, err)
		}
		if w.clock.armed() != 0 || w.service.running != 0 || (len(w.service.turns) != 0) != begun {
			t.Fatal(begun, w.clock.armed(), w.service.running, len(w.service.turns))
		}
	}
}

// A record written for a turn that ended meanwhile is removed again. Unless that
// is proven, the refusal is not.
func TestAdmitOfAnEndedTurnIsUnprovenWhileItsRecordMayStay(t *testing.T) {
	for release, unproven := range map[repo.TurnRelease]bool{"": false, repo.ReleaseUnknown: true, repo.ReleaseUnavailable: true} {
		w := newWorld(t)
		got := w.receive("t", "a")
		w.records.release = release
		w.at["records.admit"] = func() {
			if _, err := w.service.Lost(ctx, LostCommand{got.Turn, got.Round}); err != nil {
				t.Error(err)
			}
		}
		_, err := w.service.Admit(ctx, AdmitCommand{got.Turn, intent})
		if !errors.Is(err, turn.ProviderClosed) || errors.Is(err, ErrUnproven) != unproven {
			t.Fatal(release, err)
		}
	}
}
