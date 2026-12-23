package folder

import (
	"context"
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

func TestTheHistoricalRecordIsOnlyCleared(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "legacy")
	seen := must[*ObserveResult](t)(s.Observe(ctx, ObserveQuery{OperationID: pendedA}))
	if !seen.Historical || seen.Status != Unknown || len(w.calls) != 0 {
		t.Fatal(seen.Code, w.calls)
	}
	expect(t, must[*AcknowledgeResult](t)(s.Acknowledge(ctx, AcknowledgeCommand{OperationID: pendedA})).Outcome, Done, "")
	expect(t, must[*AcknowledgeResult](t)(s.Acknowledge(ctx, AcknowledgeCommand{OperationID: pendedA})).Outcome, Refused, rules.CodeNotPending)
}
