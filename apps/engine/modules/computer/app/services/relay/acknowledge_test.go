package relay

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

func TestAcknowledgeAcceptsTheExactReceiptOnce(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	if _, err := s.Read(context.Background(), readCommand(w, "call")); err != nil {
		t.Fatal(err)
	}
	receipt := s.calls[key{"handle", "call"}].receipt
	w.trace = nil
	refused := func(r capability.RelayReceipt) {
		t.Helper()
		if _, err := s.Acknowledge(context.Background(), AcknowledgeCommand{Receipt: r}); !errors.Is(err, errUnavailable) || slices.Contains(w.trace, "return") {
			t.Fatal(r, err)
		}
	}
	for _, change := range []func(*capability.RelayReceipt){
		func(r *capability.RelayReceipt) { r.ReceiptID = "x" }, func(r *capability.RelayReceipt) { r.HandleID = "x" },
		func(r *capability.RelayReceipt) { r.CallID = "x" }, func(r *capability.RelayReceipt) { r.RelayBinding = "x" },
		func(r *capability.RelayReceipt) { r.RequestSHA256 = "x" }, func(r *capability.RelayReceipt) { r.OutputSHA256 = "x" },
		func(r *capability.RelayReceipt) { r.OutputBytes = "x" },
	} {
		changed := receipt
		change(&changed)
		refused(changed)
	}
	if _, err := s.Acknowledge(context.Background(), AcknowledgeCommand{Receipt: receipt}); err != nil {
		t.Fatal(err)
	}
	entry := s.calls[key{"handle", "call"}]
	if !entry.settled || !entry.attempted || entry.call != nil || entry.receipt != (capability.RelayReceipt{}) || entry.correlation == nil {
		t.Fatal("settled record", entry)
	}
	w.trace = nil
	refused(receipt)
	refused(capability.RelayReceipt{HandleID: "handle", CallID: "call"})
}

func TestAcknowledgeNeverRetriesALostReturn(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	if _, err := s.Read(context.Background(), readCommand(w, "call")); err != nil {
		t.Fatal(err)
	}
	receipt := s.calls[key{"handle", "call"}].receipt
	lost := errors.New("lost")
	w.returnErr = lost
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Acknowledge(cancelled, AcknowledgeCommand{Receipt: receipt}); !errors.Is(err, errUnavailable) {
		t.Fatal("cancelled", err)
	}
	if _, err := s.Acknowledge(context.Background(), AcknowledgeCommand{Receipt: receipt}); err != lost {
		t.Fatal(err)
	}
	entry := s.calls[key{"handle", "call"}]
	if entry.settled || !entry.attempted || entry.call == nil {
		t.Fatal("unknown return settled", entry)
	}
	w.returnErr, w.trace = nil, nil
	if _, _, err := s.attemptReturn(receipt); !errors.Is(err, errUnavailable) || len(w.trace) != 0 {
		t.Fatal("claimed twice", err)
	}
	if _, err := s.Read(context.Background(), readCommand(w, "next")); !errors.Is(err, errUnavailable) {
		t.Fatal("chain reopened", err)
	}
}
