package folder

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func TestAnOutcomeIsAcknowledgedOverItsReceipt(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "pending")
	ask := AcknowledgeCommand{OperationID: pendedA}
	expect(t, must[*AcknowledgeResult](t)(s.Acknowledge(ctx, ask)).Outcome, Unknown, rules.CodeMutationUnknown)
	w.offered = &capability.FolderOffer{OperationID: pendedA}
	expect(t, must[*ObserveResult](t)(s.Observe(ctx, ObserveQuery{OperationID: pendedA})).Outcome, Unknown, rules.CodeInProgress)
	expect(t, must[*AcknowledgeResult](t)(s.Acknowledge(ctx, ask)).Outcome, Unknown, rules.CodeMutationUnknown)
	if w.called("ack") != 0 {
		t.Fatal(w.calls)
	}
	w.offered = completed
	seen := must[*ObserveResult](t)(s.Observe(ctx, ObserveQuery{OperationID: pendedA}))
	if seen.Mutation == nil || !seen.Mutation.Redelivered {
		t.Fatal(seen.Code)
	}
	expect(t, must[*AcknowledgeResult](t)(s.Acknowledge(ctx, ask)).Outcome, Done, "")
	if w.called("ack") != 1 || w.called("edit") != 0 {
		t.Fatal(w.calls)
	}
}

func TestOnlyThePendingEditIsAsked(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "pending")
	expect(t, must[*ObserveResult](t)(s.Observe(ctx, ObserveQuery{OperationID: "other"})).Outcome, Refused, rules.CodeNotPending)
	expect(t, must[*ObserveResult](t)(s.Observe(ctx, ObserveQuery{OperationID: pendedA, Facts: Facts{Editing: true}})).Outcome, Refused, rules.CodeInProgress)
	if len(w.calls) != 0 {
		t.Fatal(w.calls)
	}
}

func TestAHistoricalEditIsAnsweredFromItsJournal(t *testing.T) {
	ctx := context.Background()
	written := &capability.FolderWritten{RelativePath: "notes/a.txt", Operation: "edit"}
	for name, one := range map[string]struct {
		record *capability.FolderRecorded
		failed error
		status connector.RecordStatus
		code   string
		marked int
	}{
		"never admitted": {nil, nil, Done, rules.CodeNotAdmitted, 0},
		"unreadable":     {nil, errors.New("SYNTHETIC_IO"), Unknown, rules.CodeMutationUnknown, 0},
		"completed":      {&capability.FolderRecorded{Phase: "completed", Written: written}, nil, Done, "", 0},
		"failed": {&capability.FolderRecorded{Phase: "failed", Failure: "AUTHORITY_PATH_DENIED"}, nil,
			Done, rules.CodeWriteApproval, 0},
		"prepared":                  {&capability.FolderRecorded{Phase: "prepared"}, nil, Unknown, rules.CodeMutationUnknown, 1},
		"unknown":                   {&capability.FolderRecorded{Phase: "outcome_unknown"}, nil, Unknown, rules.CodeMutationUnknown, 1},
		"a phase nobody wrote":      {&capability.FolderRecorded{Phase: "queued"}, nil, Unknown, rules.CodeMutationUnknown, 0},
		"completed with no receipt": {&capability.FolderRecorded{Phase: "completed"}, nil, Unknown, rules.CodeMutationUnknown, 0},
	} {
		w, s := opened(t, "legacy")
		w.journal, w.unreadable = one.record, one.failed
		seen := must[*ObserveResult](t)(s.Observe(ctx, ObserveQuery{OperationID: pendedA}))
		if !seen.Historical || seen.Status != one.status || seen.Code != one.code || w.called("uncertain") != one.marked ||
			w.called("edit") != 0 || w.called("observe") != 0 {
			t.Error(name, seen.Status, seen.Code, w.calls)
		}
		if (seen.Mutation != nil) != (one.status == Done && one.code == "") {
			t.Error(name, "mutation", seen.Mutation)
		}
		if m := seen.Mutation; m != nil && (m.OperationID != pendedA || m.ResultRetention != "durable" || !m.Redelivered) {
			t.Error(name, *m)
		}
	}
}

func TestAnEndedRequestReadsNoJournal(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	w, s := opened(t, "legacy")
	w.journal = &capability.FolderRecorded{Phase: "prepared"}
	expect(t, must[*ObserveResult](t)(s.Observe(ended, ObserveQuery{OperationID: pendedA})).Outcome, Refused, rules.CodeResultPending)
	if len(w.calls) != 0 {
		t.Fatal(w.calls)
	}
}

func TestTheHistoricalRecordIsCleared(t *testing.T) {
	ctx := context.Background()
	_, s := opened(t, "legacy")
	expect(t, must[*AcknowledgeResult](t)(s.Acknowledge(ctx, AcknowledgeCommand{OperationID: pendedA})).Outcome, Done, "")
	expect(t, must[*AcknowledgeResult](t)(s.Acknowledge(ctx, AcknowledgeCommand{OperationID: pendedA})).Outcome, Refused, rules.CodeNotPending)
}

const marked = "setup.computer.outcomeUnknown"

// An acknowledgement takes the record away, so an edit that may have taken
// effect is offered only once the Computer carries its mark.
func TestAnUnknownHistoricalOutcomeWaitsForItsMark(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "legacy")
	w.journal = &capability.FolderRecorded{Phase: "outcome_unknown"}
	observe := func() Outcome {
		return must[*ObserveResult](t)(s.Observe(ctx, ObserveQuery{OperationID: pendedA})).Outcome
	}
	acknowledge := func() Outcome {
		return must[*AcknowledgeResult](t)(s.Acknowledge(ctx, AcknowledgeCommand{OperationID: pendedA})).Outcome
	}
	expect(t, acknowledge(), Refused, rules.CodeResultPending)
	w.recorded["uncertain"] = connector.Recorded{Status: Refused, Code: rules.CodeWriteFailed}
	expect(t, observe(), Refused, rules.CodeResultPending)
	expect(t, acknowledge(), Refused, rules.CodeResultPending)
	if w.doc.Flag(marked) || w.doc.At("computer.pendingEdit") == nil || w.called("clear") != 0 {
		t.Fatal(w.calls)
	}
	// The next look tries again, and a standing mark is not written twice.
	delete(w.recorded, "uncertain")
	expect(t, observe(), Unknown, rules.CodeMutationUnknown)
	expect(t, observe(), Unknown, rules.CodeMutationUnknown)
	if !w.doc.Flag(marked) || w.called("uncertain") != 2 {
		t.Fatal(w.calls)
	}
	expect(t, acknowledge(), Done, "")
	if w.doc.At("computer.pendingEdit") != nil {
		t.Fatal(w.calls)
	}
}

// A write whose answer was lost is settled by what the document then reads.
func TestALostMarkIsSettledByTheDocument(t *testing.T) {
	ctx := context.Background()
	for name, row := range map[string]struct {
		landed, hidden bool
		status         connector.RecordStatus
		code           string
	}{
		"written":             {true, false, Unknown, rules.CodeMutationUnknown},
		"not written":         {false, false, Refused, rules.CodeResultPending},
		"a document not read": {false, true, Unknown, rules.CodeResultPending},
	} {
		w, s := opened(t, "legacy")
		w.journal = &capability.FolderRecorded{Phase: "prepared"}
		w.recorded["uncertain"] = connector.Recorded{Status: Unknown, Code: rules.CodeWriteFailed}
		w.landed = map[string]bool{"uncertain": row.landed}
		if row.hidden {
			w.hides = "uncertain"
		}
		got := must[*ObserveResult](t)(s.Observe(ctx, ObserveQuery{OperationID: pendedA})).Outcome
		if got != (Outcome{Status: row.status, Code: row.code}) || w.called("uncertain") != 1 {
			t.Error(name, got, w.calls)
		}
	}
}

// Only a record that may have taken effect holds its acknowledgement back.
func TestASettledHistoricalRecordNeedsNoMark(t *testing.T) {
	for name, record := range map[string]*capability.FolderRecorded{
		"never admitted": nil, "failed": {Phase: "failed", Failure: "WORKSPACE_MUTATION_CONFLICT"},
	} {
		w, s := opened(t, "legacy")
		w.journal = record
		got := must[*AcknowledgeResult](t)(s.Acknowledge(context.Background(), AcknowledgeCommand{OperationID: pendedA})).Outcome
		if got.Status != Done || w.doc.Flag(marked) {
			t.Error(name, got, w.calls)
		}
	}
}

// Removing the folder ended what the mark ends, and its rule refuses a folder
// that is not there: the record must not be kept for good.
func TestARemovedFolderNeedsNoMark(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "legacy")
	w.journal = &capability.FolderRecorded{Phase: "prepared"}
	removed, err := settings.Ruled(func(s settings.State) (settings.Delta, error) { return settings.Remove(s, folderA) })(w.doc)
	if err != nil {
		t.Fatal(err)
	}
	w.doc = removed
	expect(t, must[*ObserveResult](t)(s.Observe(ctx, ObserveQuery{OperationID: pendedA})).Outcome, Unknown, rules.CodeMutationUnknown)
	expect(t, must[*AcknowledgeResult](t)(s.Acknowledge(ctx, AcknowledgeCommand{OperationID: pendedA})).Outcome, Done, "")
}

// The request can end while the record is read for an acknowledgement.
func TestARequestThatEndsDuringTheReadClearsNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	w, s := opened(t, "legacy")
	w.reading = cancel
	expect(t, must[*AcknowledgeResult](t)(s.Acknowledge(ctx, AcknowledgeCommand{OperationID: pendedA})).Outcome, Refused, rules.CodeResultPending)
	if w.called("journal") != 1 || w.called("clear") != 0 {
		t.Fatal(w.calls)
	}
}
