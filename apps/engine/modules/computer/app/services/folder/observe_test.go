package folder

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func TestOnlyThePendingEditIsAsked(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "pending")
	expect(t, must[*ObserveResult](t)(s.Observe(ctx, ObserveQuery{OperationID: "other"})).Outcome, connector.RecordRefused, rules.CodeNotPending)
	expect(t, must[*ObserveResult](t)(s.Observe(ctx, ObserveQuery{OperationID: pendedA, Facts: rules.Facts{Editing: true}})).Outcome, connector.RecordRefused, rules.CodeInProgress)
	if len(w.calls) != 0 {
		t.Fatal(w.calls)
	}
}

func TestAHistoricalEditIsAnsweredFromItsJournal(t *testing.T) {
	ctx := context.Background()
	written := &rules.Written{RelativePath: "notes/a.txt", Operation: "edit"}
	for name, one := range map[string]struct {
		record *capability.FolderRecorded
		failed error
		status connector.RecordStatus
		code   string
		marked int
	}{
		"never admitted": {nil, nil, connector.RecordDone, rules.CodeNotAdmitted, 0},
		"unreadable":     {nil, errors.New("SYNTHETIC_IO"), connector.RecordUnknown, rules.CodeMutationUnknown, 0},
		"completed":      {&capability.FolderRecorded{Phase: "completed", Written: written}, nil, connector.RecordDone, "", 0},
		"failed": {&capability.FolderRecorded{Phase: "failed", Failure: "AUTHORITY_PATH_DENIED"}, nil,
			connector.RecordDone, rules.CodeWriteApproval, 0},
		"prepared":                  {&capability.FolderRecorded{Phase: "prepared"}, nil, connector.RecordUnknown, rules.CodeMutationUnknown, 1},
		"unknown":                   {&capability.FolderRecorded{Phase: "outcome_unknown"}, nil, connector.RecordUnknown, rules.CodeMutationUnknown, 1},
		"a phase nobody wrote":      {&capability.FolderRecorded{Phase: "queued"}, nil, connector.RecordUnknown, rules.CodeMutationUnknown, 0},
		"completed with no receipt": {&capability.FolderRecorded{Phase: "completed"}, nil, connector.RecordUnknown, rules.CodeMutationUnknown, 0},
	} {
		w, s := opened(t, "legacy")
		w.journal, w.unreadable = one.record, one.failed
		seen := must[*ObserveResult](t)(s.Observe(ctx, ObserveQuery{OperationID: pendedA}))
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

func TestAnEndedRequestReadsNoJournal(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	w, s := opened(t, "legacy")
	w.journal = &capability.FolderRecorded{Phase: "prepared"}
	expect(t, must[*ObserveResult](t)(s.Observe(ended, ObserveQuery{OperationID: pendedA})).Outcome, connector.RecordRefused, rules.CodeResultPending)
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
	w.journal = &capability.FolderRecorded{Phase: "outcome_unknown"}
	observe := func() connector.Outcome {
		return must[*ObserveResult](t)(s.Observe(ctx, ObserveQuery{OperationID: pendedA})).Outcome
	}
	acknowledge := func() connector.Outcome {
		return must[*AcknowledgeResult](t)(s.Acknowledge(ctx, AcknowledgeCommand{OperationID: pendedA})).Outcome
	}
	expect(t, acknowledge(), connector.RecordRefused, rules.CodeResultPending)
	w.recorded["uncertain"] = connector.Recorded{Status: connector.RecordRefused, Code: rules.CodeWriteFailed}
	expect(t, observe(), connector.RecordRefused, rules.CodeResultPending)
	expect(t, acknowledge(), connector.RecordRefused, rules.CodeResultPending)
	if w.doc.Flag(marked) || w.doc.At("computer.pendingEdit") == nil || w.called("clear") != 0 {
		t.Fatal(w.calls)
	}
	// The next look tries again, and a standing mark is not written twice.
	delete(w.recorded, "uncertain")
	expect(t, observe(), connector.RecordUnknown, rules.CodeMutationUnknown)
	expect(t, observe(), connector.RecordUnknown, rules.CodeMutationUnknown)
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
		landed, hidden bool
		status         connector.RecordStatus
		code           string
	}{
		"written":             {true, false, connector.RecordUnknown, rules.CodeMutationUnknown},
		"not written":         {false, false, connector.RecordRefused, rules.CodeResultPending},
		"a document not read": {false, true, connector.RecordUnknown, rules.CodeResultPending},
	} {
		w, s := opened(t, "legacy")
		w.journal = &capability.FolderRecorded{Phase: "prepared"}
		w.recorded["uncertain"] = connector.Recorded{Status: connector.RecordUnknown, Code: rules.CodeWriteFailed}
		w.landed = map[string]bool{"uncertain": row.landed}
		if row.hidden {
			w.hides = "uncertain"
		}
		got := must[*ObserveResult](t)(s.Observe(ctx, ObserveQuery{OperationID: pendedA})).Outcome
		if got != (connector.Outcome{Status: row.status, Code: row.code}) || w.called("uncertain") != 1 {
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
	expect(t, must[*ObserveResult](t)(s.Observe(ctx, ObserveQuery{OperationID: pendedA})).Outcome, connector.RecordUnknown, rules.CodeMutationUnknown)
	expect(t, must[*AcknowledgeResult](t)(s.Acknowledge(ctx, AcknowledgeCommand{OperationID: pendedA})).Outcome, connector.RecordDone, "")
}
