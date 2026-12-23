package operation

import "testing"

func TestRecoverNeverSendsAgain(t *testing.T) {
	for _, c := range []struct {
		held               Record
		found              bool
		phase              Phase
		write, outstanding bool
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
	if unknown.Result != (Result{State: OutcomeUnknown, Code: Interrupted}) || !unknown.HasResult {
		t.Fatal(unknown)
	}
}

func TestWhatAnUpdateWaitsFor(t *testing.T) {
	for phase, want := range map[Phase]Obligation{
		Prepared: DispatchPrepared, Intended: DeliveryPending, Retained: DeliveryPending,
		Acknowledged: NoObligation, "": NoObligation,
	} {
		if got := in(phase).Obligation(); got != want {
			t.Error(phase, got)
		}
	}
}

func TestOnlyAKnownResultWithoutAttachmentsIsADiagnostic(t *testing.T) {
	for _, state := range []State{Completed, FailedBeforeSubmit, NotAuthenticated} {
		r := in(Retained)
		r.Result.State = state
		if !r.Diagnostic() {
			t.Error(state)
		}
	}
	for name, spoil := range map[string]func(*Record){
		"unknown":    func(r *Record) { r.Result.State = OutcomeUnknown },
		"only sent":  func(r *Record) { r.Result.State = SendRequested },
		"attachment": func(r *Record) { r.Kind = Attachment },
		"a file":     func(r *Record) { r.Result.Attachments = 1 },
		"a byte":     func(r *Record) { r.Result.Bytes = 1 },
		"a cleanup":  func(r *Record) { r.Result.Cleanup = Removed },
		"no result":  func(r *Record) { r.HasResult = false },
		"prepared":   func(r *Record) { r.Phase = Prepared },
		"delivered":  func(r *Record) { r.Phase = Acknowledged },
	} {
		r := in(Retained)
		spoil(&r)
		if r.Diagnostic() {
			t.Error(name)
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
	if next.Result != (Result{State: OutcomeUnknown, Code: Interrupted}) {
		t.Error(next.Result)
	}
}
