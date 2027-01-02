package write

import (
	"errors"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

func find(t *testing.T, l *editLedger, record *editRecord) capabilityport.FoundWrite {
	t.Helper()
	if record != nil {
		l.records["op"] = record
	}
	found, err := over(l).Find(capabilityport.WriteFindParams{
		Operation: "op",
		Workspace: "work",
		Path:      "note.md",
		Caller:    identity.ChatGPT,
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func attempt(path string, engine capabilityport.MutationAttempt) *Attempt {
	return Fixture{
		Workspace: "work",
		Path:      path,
		Engine:    engine,
	}.Attempt()
}

func TestFindAnswersWhatTheLedgerHolds(t *testing.T) {
	refused, engine := errors.New("refused"), &heldEngine{}
	for name, tc := range map[string]struct {
		record  *editRecord
		missing bool
		earlier bool
		engine  capabilityport.MutationAttempt
		failure error
	}{
		"missing": {missing: true},
		"rested refusal": {
			record: &editRecord{
				settled: true,
				rested:  true,
				failure: refused,
			},
			failure: refused,
		},
		"rested": {
			record: &editRecord{
				settled: true,
				rested:  true,
			},
			earlier: true,
		},
		"retained": {
			record: &editRecord{
				attempt: attempt("note.md", engine),
				failure: refused,
			},
			engine:  engine,
			failure: refused,
		},
	} {
		found := find(t, newLedger(), tc.record)
		if found.Missing() != tc.missing || found.Earlier() != tc.earlier || found.Engine() != tc.engine || found.Failure() != tc.failure {
			t.Fatal(name, found)
		}
	}
	for name, tc := range map[string]struct {
		record *editRecord
		code   string
	}{
		"other kind": {&editRecord{settled: true}, "COMPUTER_MUTATION_OPERATION_CONFLICT"},
		"other path": {&editRecord{
			settled: true,
			attempt: attempt("other.md", nil),
		}, "COMPUTER_MUTATION_OPERATION_CONFLICT"},
		"pending": {&editRecord{
			pending: true,
			attempt: attempt("note.md", nil),
		}, "COMPUTER_MUTATION_IN_PROGRESS"},
	} {
		l := newLedger()
		l.records["op"] = tc.record
		found, err := over(l).Find(capabilityport.WriteFindParams{
			Operation: "op",
			Workspace: "work",
			Path:      "note.md",
			Caller:    identity.ChatGPT,
		})
		requireCode(t, err, tc.code)
		if found != nil {
			t.Fatal(name, "disclosed")
		}
	}
}

func TestAppearedSeesALaterAttempt(t *testing.T) {
	l := newLedger()
	found := find(t, l, nil)
	if found.Appeared() {
		t.Fatal("an attempt nobody admitted")
	}
	l.records["op"] = &editRecord{pending: true}
	if !found.Appeared() {
		t.Fatal("the later attempt was not seen")
	}
}

// Only the attempt that was looked at is settled.
func TestSettleSettlesOnlyTheAttemptThatWasLookedAt(t *testing.T) {
	l := newLedger()
	original := &editRecord{attempt: attempt("note.md", &heldEngine{})}
	found := find(t, l, original)
	l.records["op"] = &editRecord{attempt: attempt("note.md", nil)}
	found.Settle()
	if l.records["op"].settled {
		t.Fatal("another attempt was settled")
	}
	l.records["op"] = original
	found.Settle()
	if !original.settled {
		t.Fatal("the looked at attempt stayed open")
	}
	find(t, newLedger(), nil).Settle()
}
