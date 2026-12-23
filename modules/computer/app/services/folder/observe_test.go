package folder

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	rules "github.com/legrch/farol/modules/computer/domain/folder"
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
		status capability.RecordStatus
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
