package session

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// Without its kept original a summary is neither sent nor observed, and a
// source is not retired.
func TestAnEffectNeedsTheKeptSource(t *testing.T) {
	w := build(t)
	c := w.start()
	port := adapter{c}
	ask := session.SummaryAsk{Binding: thread, Epoch: 1, Request: request}
	blocked := func(outcome session.Outcome, code string) {
		t.Helper()
		if outcome != session.ReceiptBlocked || code != "CONTEXT_SOURCE_UNAVAILABLE" {
			t.Error(outcome, code)
		}
	}
	check := func() {
		t.Helper()
		for _, call := range []func() (session.SummaryReceipt, error){
			func() (session.SummaryReceipt, error) { return port.Request(bg, ask) },
			func() (session.SummaryReceipt, error) { return port.Observe(bg, ask) },
		} {
			got, err := call()
			if err != nil {
				t.Fatal(err)
			}
			blocked(got.Outcome, got.Code)
		}
	}
	retirement := session.RetirementAsk{Binding: thread, Epoch: 1, OperationID: request.OperationID}
	check()
	got, _ := port.Retire(bg, retirement)
	blocked(got.Outcome, got.Code)
	w.store.originals["thread-1/"+request.OperationID] = session.Original{
		OperationID: request.OperationID, Binding: thread, Source: request.Source, SourceBoundary: "other",
	}
	check()
	// An original that cannot be read decides nothing.
	w.store.fail = "source"
	if got, err := port.Retire(bg, retirement); got.Outcome != "" || !errors.Is(err, client.ErrSummaryUnread) {
		t.Error(got, err)
	}
	if len(w.engine.effects) != 0 {
		t.Error(w.engine.effects)
	}
}

func TestASummaryThatFailsIsUnresolved(t *testing.T) {
	w := build(t)
	w.engine.fail["request"] = failed
	_, err := w.start().Replace(bg, compaction("turn-1"))
	refused(t, err, SummaryUnknown)
	if code := w.current().BlockedCode; code == nil || *code != "SUMMARY_SUBMISSION_UNRESOLVED" {
		t.Error(code)
	}
}

// The host takes the replacement as the answer to its request: nothing is
// offered, and only its own word confirms.
func TestTheHostConfirmsNothingByItself(t *testing.T) {
	port := adapter{build(t).start()}
	checkpoint := session.Envelope{CheckpointID: "checkpoint-1", OperationID: "operation-1"}
	offered, _ := port.Offer(bg, checkpoint)
	reconciled, _ := port.Reconcile(bg, checkpoint)
	if offered.Outcome != session.ReceiptAwaiting || reconciled.Outcome != session.ReceiptAwaiting {
		t.Error(offered, reconciled)
	}
	// With no request to hand it to, the checkpoint is not judged.
	if got, err := port.Preflight(bg, checkpoint); err == nil || got.Outcome != "" {
		t.Error(got, err)
	}
}
