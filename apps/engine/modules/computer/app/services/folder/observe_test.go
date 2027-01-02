package folder

import (
	"context"
	"errors"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func TestOnlyThePendingEditIsAsked(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "pending")
	expect(t, must[*ObserveFolderResult](t)(s.ObserveFolder(ctx, ObserveFolderCommand{OperationID: "other"})).Outcome, connector.RecordRefused, folder.CodeNotPending)
	if len(w.calls) != 0 {
		t.Fatal(w.calls)
	}
}

func TestAHistoricalEditIsAnsweredFromItsJournal(t *testing.T) {
	ctx := context.Background()
	written := &mutation.Receipt{
		RelativePath: "notes/a.txt",
		Operation:    "edit",
	}
	for name, one := range map[string]struct {
		record *capabilityport.FolderRecorded
		failed error
		status connector.RecordStatus
		code   string
		marked int
	}{
		"never admitted": {nil, nil, connector.RecordDone, folder.CodeNotAdmitted, 0},
		"unreadable":     {nil, errors.New("SYNTHETIC_IO"), connector.RecordUnknown, folder.CodeMutationUnknown, 0},
		"completed": {&capabilityport.FolderRecorded{
			Phase:   "completed",
			Written: written,
		}, nil, connector.RecordDone, "", 0},
		"failed": {&capabilityport.FolderRecorded{
			Phase:   "failed",
			Failure: "AUTHORITY_PATH_DENIED",
		}, nil,
			connector.RecordDone, folder.CodeWriteApproval, 0},
		"prepared":                  {&capabilityport.FolderRecorded{Phase: "prepared"}, nil, connector.RecordUnknown, folder.CodeMutationUnknown, 1},
		"unknown":                   {&capabilityport.FolderRecorded{Phase: "outcome_unknown"}, nil, connector.RecordUnknown, folder.CodeMutationUnknown, 1},
		"a phase nobody wrote":      {&capabilityport.FolderRecorded{Phase: "queued"}, nil, connector.RecordUnknown, folder.CodeMutationUnknown, 0},
		"completed with no receipt": {&capabilityport.FolderRecorded{Phase: "completed"}, nil, connector.RecordUnknown, folder.CodeMutationUnknown, 0},
	} {
		w, s := opened(t, "legacy")
		w.journal, w.unreadable = one.record, one.failed
		seen := must[*ObserveFolderResult](t)(s.ObserveFolder(ctx, ObserveFolderCommand{OperationID: pendedA}))
		checkOffer(t, ctx, s, pendedA, seen.Offered, true)
		if !seen.Historical || seen.Status != one.status || seen.Code != one.code || w.called("uncertain") != one.marked ||
			w.called("edit") != 0 || w.called("observe") != 0 {
			t.Error(name, seen.Status, seen.Code, w.calls)
		}
		if (seen.Mutation != nil) != (one.status == connector.RecordDone && one.code == "") {
			t.Error(name, "mutation", seen.Mutation)
		}
		if m := seen.Mutation; m != nil && (m.OperationID != pendedA || m.ResultRetention != "durable" || !m.Redelivered) {
			t.Error(name, *m)
		}
	}
}

func TestAnObservationThatEndsDuringTheReadOffersNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w, s := opened(t, "legacy")
	w.reading = cancel
	seen := must[*ObserveFolderResult](t)(s.ObserveFolder(ctx, ObserveFolderCommand{OperationID: pendedA}))
	checkOffer(t, ctx, s, pendedA, seen.Offered, false)
	expect(t, seen.Outcome, connector.RecordRefused, folder.CodeResultPending)
	if seen.Mutation != nil {
		t.Fatal("an ended request was told of a write", seen.Mutation)
	}
	w.reading = nil
	again := must[*ObserveFolderResult](t)(s.ObserveFolder(context.Background(), ObserveFolderCommand{OperationID: pendedA}))
	checkOffer(t, context.Background(), s, pendedA, again.Offered, true)
}

func TestAnEndedRequestReadsNoJournal(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	w, s := opened(t, "legacy")
	w.journal = &capabilityport.FolderRecorded{Phase: "prepared"}
	seen := must[*ObserveFolderResult](t)(s.ObserveFolder(ended, ObserveFolderCommand{OperationID: pendedA}))
	checkOffer(t, ended, s, pendedA, seen.Offered, false)
	expect(t, seen.Outcome, connector.RecordRefused, folder.CodeResultPending)
	if len(w.calls) != 0 {
		t.Fatal(w.calls)
	}
}

const marked = "setup.computer.outcomeUnknown"

// An acknowledgement takes the record away, so an edit that may have taken
// effect is offered only once the Computer carries its mark.
func TestAnUnknownHistoricalOutcomeWaitsForItsMark(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "legacy")
	w.journal = &capabilityport.FolderRecorded{Phase: "outcome_unknown"}
	observe := func(want string) connector.Outcome {
		result := must[*ObserveFolderResult](t)(s.ObserveFolder(ctx, ObserveFolderCommand{OperationID: pendedA}))
		if result.Offered != want {
			t.Fatalf("offered %q, want %q", result.Offered, want)
		}
		return result.Outcome
	}
	acknowledge := func() connector.Outcome {
		return must[*AcknowledgeFolderResult](t)(s.AcknowledgeFolder(ctx, AcknowledgeFolderCommand{OperationID: pendedA})).Outcome
	}
	expect(t, acknowledge(), connector.RecordRefused, folder.CodeResultPending)
	w.recorded["uncertain"] = connector.Recorded{
		Status: connector.RecordRefused,
		Code:   folder.CodeWriteFailed,
	}
	expect(t, observe(""), connector.RecordRefused, folder.CodeResultPending)
	expect(t, acknowledge(), connector.RecordRefused, folder.CodeResultPending)
	if w.doc.Flag(marked) || w.doc.At("computer.pendingEdit") == nil || w.called("clear") != 0 {
		t.Fatal(w.calls)
	}
	// The next look tries again, and a standing mark is not written twice.
	delete(w.recorded, "uncertain")
	expect(t, observe(pendedA), connector.RecordUnknown, folder.CodeMutationUnknown)
	expect(t, observe(pendedA), connector.RecordUnknown, folder.CodeMutationUnknown)
	if !w.doc.Flag(marked) || w.called("uncertain") != 2 {
		t.Fatal(w.calls)
	}
	expect(t, acknowledge(), connector.RecordDone, "")
	if w.doc.At("computer.pendingEdit") != nil {
		t.Fatal(w.calls)
	}
}

// A write whose answer was lost is settled by what the document then reads.
func TestALostMarkIsSettledByTheDocument(t *testing.T) {
	ctx := context.Background()
	for name, row := range map[string]struct {
		landed bool
		hidden bool
		status connector.RecordStatus
		code   string
	}{
		"written":             {true, false, connector.RecordUnknown, folder.CodeMutationUnknown},
		"not written":         {false, false, connector.RecordRefused, folder.CodeResultPending},
		"a document not read": {false, true, connector.RecordUnknown, folder.CodeResultPending},
	} {
		w, s := opened(t, "legacy")
		w.journal = &capabilityport.FolderRecorded{Phase: "prepared"}
		w.recorded["uncertain"] = connector.Recorded{
			Status: connector.RecordUnknown,
			Code:   folder.CodeWriteFailed,
		}
		w.landed = map[string]bool{"uncertain": row.landed}
		if row.hidden {
			w.hides = "uncertain"
		}
		seen := must[*ObserveFolderResult](t)(s.ObserveFolder(ctx, ObserveFolderCommand{OperationID: pendedA}))
		checkOffer(t, ctx, s, pendedA, seen.Offered, row.landed)
		got := seen.Outcome
		if got != (connector.Outcome{
			Status: row.status,
			Code:   row.code,
		}) || w.called("uncertain") != 1 {
			t.Error(name, got, w.calls)
		}
	}
}

// Removing the folder ended what the mark ends, and its rule refuses a folder
// that is not there: the record must not be kept for good.
func TestARemovedFolderNeedsNoMark(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "legacy")
	w.journal = &capabilityport.FolderRecorded{Phase: "prepared"}
	removed, err := settings.Ruled(func(s settings.State) (settings.Delta, error) { return settings.Remove(s, folderA) })(w.doc)
	if err != nil {
		t.Fatal(err)
	}
	w.doc = removed
	expect(t, must[*ObserveFolderResult](t)(s.ObserveFolder(ctx, ObserveFolderCommand{OperationID: pendedA})).Outcome, connector.RecordUnknown, folder.CodeMutationUnknown)
	expect(t, must[*AcknowledgeFolderResult](t)(s.AcknowledgeFolder(ctx, AcknowledgeFolderCommand{OperationID: pendedA})).Outcome, connector.RecordDone, "")
}
