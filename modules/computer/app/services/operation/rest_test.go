package operation

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
	"github.com/legrch/farol/modules/computer/domain/ledger"
)

// mutate admits one connector mutation as its service does and ends it.
func mutate(t *testing.T, view repo.Ledger[*fileAttempt], id string, attempt *fileAttempt, owner *repo.RunToken, outcome ledger.Outcome) ledger.Refusal {
	t.Helper()
	refusal, err := view.Admit(context.Background(), repo.LedgerAdmission[*fileAttempt]{OperationID: id, Attempt: attempt, Owner: owner,
		Decide: func(h repo.LedgerHeld[*fileAttempt]) ledger.Refusal {
			_, exists := h.Attempt(id)
			return ledger.AdmitConnectorMutation(*h.State(), false, exists, h.Len())
		}})
	if err != nil {
		t.Fatal(id, err)
	}
	if refusal == ledger.Admitted {
		view.With(func(h repo.LedgerHeld[*fileAttempt]) { h.Finish(id, outcome) })
	}
	return refusal
}

var done = ledger.Outcome{Settled: true}

func TestASettledRecordLeavesAFullLedger(t *testing.T) {
	_, records, claimed := newRecords(t)
	view, err := records.Mutations()
	if err != nil {
		t.Fatal(err)
	}
	refused := errors.New("refused before the engine")
	run := new(repo.RunToken)
	// The oldest may not go: its outcome is unknown, or a self-test run owns it.
	mutate(t, view, "unknown", &fileAttempt{}, nil, ledger.Outcome{})
	mutate(t, view, "run", &fileAttempt{}, run, done)
	mutate(t, view, "refused", &fileAttempt{unran: true}, nil, ledger.Outcome{Failure: refused, Settled: true})
	mutate(t, view, "ran", &fileAttempt{}, nil, ledger.Outcome{Failure: refused, Settled: true})
	for n := 4; n < ledger.Capacity+2; n++ {
		if got := mutate(t, view, strconv.Itoa(n), &fileAttempt{}, nil, done); got != ledger.Admitted {
			t.Fatal("record", n, got)
		}
	}
	view.With(func(h repo.LedgerHeld[*fileAttempt]) {
		if h.Len() != ledger.Capacity {
			t.Error("resident", h.Len())
		}
		for _, id := range []string{"refused", "ran"} {
			attempt, ok := h.Attempt(id)
			if e := h.Entry(id); !ok || attempt != nil || !e.Rested || !e.Earlier || e.Phase != ledger.Settled {
				t.Error(id, attempt, e)
			}
		}
		// Only the refusal that the journal cannot tell is kept.
		if !errors.Is(h.Failure("refused"), refused) || h.Failure("ran") != nil {
			t.Error("kept failure", h.Failure("refused"), h.Failure("ran"))
		}
		for _, id := range []string{"unknown", "run"} {
			if attempt, _ := h.Attempt(id); attempt == nil || h.Entry(id).Rested {
				t.Error("rested", id)
			}
		}
	})
	claims := len(*claimed)
	for _, id := range []string{"refused", "ran"} {
		if got := mutate(t, view, id, &fileAttempt{}, nil, done); got != ledger.Exists || len(*claimed) != claims {
			t.Fatal("a rested ID ran again", id, got)
		}
	}
	// A rested record is no Settings edit, and owes retirement nothing.
	read, err := records.ReadEdit(context.Background(), "ran", settingsEdit)
	if err != nil || !read.Found || read.Read != ledger.SettingsCrossed {
		t.Fatal("rested record read as", read, err)
	}
	view.With(func(h repo.LedgerHeld[*fileAttempt]) { h.Finish("unknown", done) })
	if out, err := records.Freeze(context.Background(), FreezeCommand{Unknown: errors.New("unknown")}); err != nil || out.Retired != nil {
		t.Fatal("retirement", out, err)
	}
}

// A command that may have written beside its reach still withholds the self-test
// once it left memory.
func TestARestedCommandStillWithholdsTheSelfTest(t *testing.T) {
	_, records, _ := newRecords(t)
	view, err := records.Processes()
	if err != nil {
		t.Fatal(err)
	}
	collected := make(chan struct{})
	close(collected)
	command := func(id string, facts ledger.Process) {
		refusal, err := view.Admit(context.Background(), repo.LedgerAdmission[*processAttempt]{OperationID: id, Attempt: &processAttempt{facts: facts},
			Decide: func(h repo.LedgerHeld[*processAttempt]) ledger.Refusal {
				return ledger.AdmitConnectorProcess(*h.State(), false, h.Entries(), false, h.Len())
			}})
		if refusal != ledger.Admitted || err != nil {
			t.Fatal(id, refusal, err)
		}
		view.With(func(h repo.LedgerHeld[*processAttempt]) { h.Finish(id, done) })
	}
	clean := ledger.Process{Result: true, Service: true, Published: true, Released: true, GroupConfirmed: true, DescendantConfirmed: true, Write: true, Collection: collected}
	loose := clean
	loose.DescendantConfirmed = false
	command("loose", loose)
	for n := 1; n < ledger.Capacity+1; n++ {
		command(strconv.Itoa(n), clean)
	}
	view.With(func(h repo.LedgerHeld[*processAttempt]) {
		if !h.Entry("loose").Rested {
			t.Fatal("the oldest command stayed")
		}
		withheld := 0
		h.Records()(func(id string, e ledger.Entry, _ *repo.RunToken) bool {
			if !ledger.StagingEligible(e) {
				withheld++
				if id != "loose" {
					t.Error("withheld by", id)
				}
			}
			return true
		})
		if withheld != 1 {
			t.Error("withheld", withheld)
		}
	})
}

// Nothing leaves that the journal cannot answer for: the ledger stays full.
func TestALedgerOfUnknownOutcomesStaysFull(t *testing.T) {
	_, records, _ := newRecords(t)
	view, err := records.Mutations()
	if err != nil {
		t.Fatal(err)
	}
	for n := range ledger.Capacity {
		mutate(t, view, strconv.Itoa(n), &fileAttempt{}, nil, ledger.Outcome{})
	}
	if got := mutate(t, view, "next", &fileAttempt{}, nil, done); got != ledger.Exhausted {
		t.Fatal(got)
	}
}
