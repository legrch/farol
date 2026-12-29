package folder

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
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

func TestTheHistoricalRecordIsCleared(t *testing.T) {
	ctx := context.Background()
	_, s := opened(t, "legacy")
	expect(t, must[*AcknowledgeResult](t)(s.Acknowledge(ctx, AcknowledgeCommand{OperationID: pendedA})).Outcome, Done, "")
	expect(t, must[*AcknowledgeResult](t)(s.Acknowledge(ctx, AcknowledgeCommand{OperationID: pendedA})).Outcome, Refused, rules.CodeNotPending)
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
