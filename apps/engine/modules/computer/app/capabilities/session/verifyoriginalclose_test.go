package session

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/tests/support/refusal"
)

func (g guardDouble) Close() {
	g.calls.add("guard close")
}

func (t *transportDouble) Close(context.Context) error {
	t.calls.add("transport close")
	if t.onClose != nil {
		t.onClose()
	}
	return t.closeErr
}

func (h *harness) verifyClose(q capabilityport.OriginalClose) error {
	return h.service.VerifyOriginalClose(context.Background(), q)
}

func TestVerifyOriginalCloseMatchesOnlyTheExactAcknowledgement(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	if _, err := h.close("close", func(c *connector.CloseCommand) { c.OriginalStopParent = "parent" }); err != nil {
		t.Fatal(err)
	}
	exact := capabilityport.OriginalClose{
		ParentID:          "parent",
		OperationID:       "close",
		ReceiptDigest:     "digest-close",
		BackendGeneration: "backend",
		RuntimeID:         "runtime",
	}
	if err := h.verifyClose(exact); err != nil {
		t.Fatal("exact acknowledgement refused", err)
	}
	for name, change := range map[string]func(*capabilityport.OriginalClose){
		"parent":         func(q *capabilityport.OriginalClose) { q.ParentID = "other" },
		"empty parent":   func(q *capabilityport.OriginalClose) { q.ParentID = "" },
		"operation":      func(q *capabilityport.OriginalClose) { q.OperationID = "other" },
		"empty op":       func(q *capabilityport.OriginalClose) { q.OperationID = "" },
		"digest":         func(q *capabilityport.OriginalClose) { q.ReceiptDigest = "digest-other" },
		"empty digest":   func(q *capabilityport.OriginalClose) { q.ReceiptDigest = "" },
		"backend":        func(q *capabilityport.OriginalClose) { q.BackendGeneration = "other" },
		"runtime":        func(q *capabilityport.OriginalClose) { q.RuntimeID = "other" },
		"everything off": func(q *capabilityport.OriginalClose) { *q = capabilityport.OriginalClose{} },
	} {
		q := exact
		change(&q)
		if err := h.verifyClose(q); !refusal.Is(err, workspace.Unavailable()) {
			t.Fatal(name, "accepted", err)
		}
	}
	h.open("second")
	if err := h.verifyClose(exact); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("verified while a slot is current", err)
	}
}

func TestVerifyOriginalCloseRefusesWithoutAClose(t *testing.T) {
	h := newHarness(t)
	q := capabilityport.OriginalClose{
		ParentID:          "parent",
		OperationID:       "close",
		ReceiptDigest:     "digest-close",
		BackendGeneration: "backend",
		RuntimeID:         "runtime",
	}
	if err := h.verifyClose(q); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("verified with no Close", err)
	}
}
