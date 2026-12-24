package operation

import (
	"strings"
	"testing"
	"time"
)

const (
	one   = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90"
	other = "7c2e9d14-8b5f-4a36-a0d7-13f4c9e82b6a"
)

var (
	made = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	now  = made.Add(time.Second)
)

func in(phase Phase) Record {
	r := Record{ID: one, Kind: Readonly, Phase: phase, Created: made, Updated: made}
	if phase == Retained || phase == Acknowledged {
		r.Result, r.HasResult = Result{State: Completed, Deltas: 3}, true
	}
	return r
}

func TestAResultHasABoundForEveryFact(t *testing.T) {
	widest := Result{
		State: OutcomeUnknown, Code: "A" + strings.Repeat("_", 118) + "9", Deltas: MaxInteger,
		Characters: MaxInteger, Attachments: 4, Bytes: 20 << 20, Cleanup: PendingCleanup,
	}
	for _, state := range []State{Completed, SendRequested, NotAuthenticated, FailedBeforeSubmit, OutcomeUnknown} {
		if !(Result{State: state}).Valid() {
			t.Error(state)
		}
	}
	if !widest.Valid() || !(Result{State: Completed, Cleanup: Removed}).Valid() {
		t.Fatal("the widest result is refused")
	}
	for name, spoil := range map[string]func(*Result){
		"no state":        func(r *Result) { r.State = "" },
		"another state":   func(r *Result) { r.State = "finished" },
		"another cleanup": func(r *Result) { r.Cleanup = "kept" },
		"a long code":     func(r *Result) { r.Code += "A" },
		"a digit first":   func(r *Result) { r.Code = "1A" },
		"an underscore":   func(r *Result) { r.Code = "_A" },
		"lower case":      func(r *Result) { r.Code = "Ab" },
		"a newline":       func(r *Result) { r.Code = "AB\n" },
		"negative deltas": func(r *Result) { r.Deltas = -1 },
		"past integers":   func(r *Result) { r.Deltas++ },
		"negative text":   func(r *Result) { r.Characters = -1 },
		"long text":       func(r *Result) { r.Characters++ },
		"five files":      func(r *Result) { r.Attachments++ },
		"negative files":  func(r *Result) { r.Attachments = -1 },
		"too many bytes":  func(r *Result) { r.Bytes++ },
		"negative bytes":  func(r *Result) { r.Bytes = -1 },
	} {
		r := widest
		spoil(&r)
		if r.Valid() {
			t.Error("accepted", name)
		}
	}
}

func TestARecordAndItsResultAreJudgedApart(t *testing.T) {
	// The stored schema ties no phase to a result.
	early := in(Prepared)
	early.Result, early.HasResult = Result{State: Completed}, true
	empty := in(Retained)
	empty.Result, empty.HasResult = Result{}, false
	for _, record := range []Record{in(Prepared), in(Intended), in(Retained), in(Acknowledged), early, empty} {
		if !record.Valid() {
			t.Error(record)
		}
	}
	for name, spoil := range map[string]func(*Record){
		"no phase":            func(r *Record) { r.Phase = "" },
		"another phase":       func(r *Record) { r.Phase = "sent" },
		"another kind":        func(r *Record) { r.Kind = "connector" },
		"no operation":        func(r *Record) { r.ID = "" },
		"a bad result":        func(r *Record) { r.Result.State = "" },
		"an unreported facts": func(r *Record) { r.HasResult = false },
	} {
		r := in(Retained)
		spoil(&r)
		if r.Valid() {
			t.Error("accepted", name)
		}
	}
}

func TestAnIdentifierIsALowerCaseUUIDOfVersionFour(t *testing.T) {
	for _, id := range []string{one, other, "00000000-0000-4000-8000-000000000000", "ffffffff-ffff-4fff-bfff-ffffffffffff"} {
		if !Identifier(id) {
			t.Error(id)
		}
	}
	for _, id := range []string{
		"", one[:35], one + "0", one + "\n", strings.ToUpper(one), strings.ReplaceAll(one, "-", "_"),
		one[:14] + "1" + one[15:], one[:19] + "c" + one[20:], "g" + one[1:], one[:8] + "0" + one[9:],
	} {
		if Identifier(id) {
			t.Error("accepted", id)
		}
	}
}

func TestAnAttemptHoldsOnlyItsOwnReadonlyOperation(t *testing.T) {
	shared, deep := Journal{}, Journal{Attempt: one}
	if shared.Deep() || !deep.Deep() || !shared.Valid() || !deep.Valid() || (Journal{Attempt: "../escape"}).Valid() {
		t.Fatal("journals")
	}
	for _, c := range []struct {
		journal Journal
		id      string
		kind    Kind
		want    bool
	}{
		{shared, one, Readonly, true}, {shared, other, Attachment, true},
		{deep, one, Readonly, true}, {deep, other, Readonly, false}, {deep, one, Attachment, false},
	} {
		if got := c.journal.Holds(c.id, c.kind); got != c.want {
			t.Error(c, got)
		}
	}
}
