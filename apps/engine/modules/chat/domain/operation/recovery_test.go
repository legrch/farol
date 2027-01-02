package operation

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

func TestRecoverNeverSendsAgain(t *testing.T) {
	for _, c := range []struct {
		held        Record
		found       bool
		phase       Phase
		write       bool
		outstanding bool
	}{
		{Record{}, false, "", false, false},
		{in(Prepared), true, Acknowledged, true, false},
		{in(Intended), true, Retained, true, true},
		{in(Retained), true, Retained, false, true},
		{in(Acknowledged), true, Acknowledged, false, false},
	} {
		next, write, outstanding := Recover(c.held, c.found, now)
		if next.Phase != c.phase || write != c.write || outstanding != c.outstanding {
			t.Error(c.held.Phase, next.Phase, write, outstanding)
		}
		if write && (!next.Updated.Equal(now) || !next.Created.Equal(made) || !next.Valid()) {
			t.Error(next)
		}
		if !write && next != c.held {
			t.Error("changed without a write", next)
		}
	}
	// Whatever a restart finds, no intent can be recorded for it again.
	for _, phase := range []Phase{Prepared, Intended, Retained, Acknowledged} {
		next, _, _ := Recover(in(phase), true, now)
		if _, write, err := Intend(next, true, one, now); write || err == nil {
			t.Error(phase, "can send after a restart", err)
		}
	}
	unknown, _, _ := Recover(in(Intended), true, now)
	if unknown.Result != (Result{
		State: OutcomeUnknown,
		Code:  Interrupted,
	}) || !unknown.HasResult {
		t.Fatal(unknown)
	}
}

// Whatever result the record holds, only its phase settles it. The run marker is
// no part of the rule: a run that was not closed changes none of these.
func TestAStartThatKeepsHistoryReopensOnlyWhatIsSettled(t *testing.T) {
	if next, write, settled := Reopen(Record{}, false, now); write || !settled || next != (Record{}) {
		t.Error("nothing stored", next, write, settled)
	}
	results := []State{"", Completed, SendRequested, NotAuthenticated, FailedBeforeSubmit, OutcomeUnknown}
	for phase, want := range map[Phase]struct {
		write   bool
		settled bool
	}{
		Prepared:     {true, true},
		Intended:     {false, false},
		Retained:     {false, false},
		Acknowledged: {false, true},
	} {
		for _, state := range results {
			held := in(phase)
			held.Result, held.HasResult = Result{State: state}, state != ""
			next, write, settled := Reopen(held, true, now)
			if write != want.write || settled != want.settled {
				t.Error(phase, state, write, settled)
			}
			if !write && next != held {
				t.Error(phase, state, "changed without a write", next)
			}
			if write && (next.Phase != Acknowledged || next.ID != held.ID || next.Result != held.Result ||
				next.HasResult != held.HasResult || !next.Updated.Equal(now) || !next.Created.Equal(made)) {
				t.Error(phase, state, next)
			}
			// Nothing that is reopened can be sent for the stored operation.
			if _, write, err := Intend(next, true, one, now); settled && (write || err == nil) {
				t.Error(phase, state, "can send", err)
			}
		}
	}
}

func TestOnlyAMessageThatMayHaveLeftIsUnsettled(t *testing.T) {
	with := func(phase Phase, state State) Record {
		held := in(phase)
		if state != "" {
			held.Result, held.HasResult = Result{State: state}, true
		}
		return held
	}
	for _, c := range []struct {
		held      Record
		unsettled bool
	}{
		{with(Prepared, ""), false},
		{with(Intended, ""), true},
		{with(Retained, Completed), true},
		{with(Retained, OutcomeUnknown), true},
		{with(Retained, SendRequested), false},
		{with(Retained, FailedBeforeSubmit), false},
		{with(Retained, NotAuthenticated), false},
		{with(Acknowledged, Completed), false},
		{with(Acknowledged, ""), false},
	} {
		if Unsettled(c.held, true) != c.unsettled || Unsettled(c.held, false) {
			t.Error(c.held.Phase, c.held.Result.State)
		}
		next, write := Dismiss(c.held, true, now)
		if write != c.unsettled || !write && next != c.held {
			t.Error(c.held.Phase, c.held.Result.State, next, write)
		}
		if write && (next.Phase != Acknowledged || !next.HasResult || !next.Valid() || !next.Updated.Equal(now) || Unsettled(next, true)) {
			t.Error(next)
		}
	}
	// Without a result it is kept as interrupted, never as one that sent nothing.
	next, _ := Dismiss(in(Intended), true, now)
	if next.Result != (Result{
		State: OutcomeUnknown,
		Code:  Interrupted,
	}) {
		t.Error(next.Result)
	}
}

func TestAnIntentWithAnAnswerKeepsItUntilAcknowledged(t *testing.T) {
	held := in(Retained)
	held.Phase = Intended
	if _, write, err := Retain(held, true, one, Result{State: OutcomeUnknown}, now); err != domain.ErrOperationConflict || write {
		t.Fatal("late answer replaced the first", write, err)
	}
	next, write, waiting := Recover(held, true, now)
	if !write || !waiting || next.Phase != Retained || !next.HasResult || next.Result != held.Result {
		t.Fatal(next, write, waiting)
	}
	if again, write, waiting := Recover(next, true, now); write || !waiting || again != next {
		t.Fatal("missing acknowledgement", again, write, waiting)
	}
	if _, write, err := Acknowledge(next, true, other, now); err != domain.ErrOperationNotFound || write {
		t.Fatal("another turn acknowledged the result", write, err)
	}
	if ack, write, err := Acknowledge(next, true, one, now); err != nil || !write || ack.Result != held.Result || ack.Phase != Acknowledged {
		t.Fatal(ack, write, err)
	}
}
