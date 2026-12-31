package session

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func (g guardDouble) Close() { g.calls.add("guard close") }

func (t *transportDouble) Close(context.Context) error {
	t.calls.add("transport close")
	if t.onClose != nil {
		t.onClose()
	}
	return t.closeErr
}

// originalClose is what one VerifyOriginalClose names.
type originalClose struct {
	ParentID, OperationID, ReceiptDigest, BackendGeneration, RuntimeID string
}

func (h *harness) verifyClose(q originalClose) error {
	return h.service.VerifyOriginalClose(context.Background(), q.ParentID, q.OperationID, q.ReceiptDigest, q.BackendGeneration, q.RuntimeID)
}

func TestVerifyOriginalCloseMatchesOnlyTheExactAcknowledgement(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	if _, err := h.close("close", func(c *connector.CloseCommand) { c.OriginalStopParent = "parent" }); err != nil {
		t.Fatal(err)
	}
	exact := originalClose{ParentID: "parent", OperationID: "close", ReceiptDigest: "digest-close", BackendGeneration: "backend", RuntimeID: "runtime"}
	if err := h.verifyClose(exact); err != nil {
		t.Fatal("exact acknowledgement refused", err)
	}
	for name, change := range map[string]func(*originalClose){
		"parent":         func(q *originalClose) { q.ParentID = "other" },
		"empty parent":   func(q *originalClose) { q.ParentID = "" },
		"operation":      func(q *originalClose) { q.OperationID = "other" },
		"empty op":       func(q *originalClose) { q.OperationID = "" },
		"digest":         func(q *originalClose) { q.ReceiptDigest = "digest-other" },
		"empty digest":   func(q *originalClose) { q.ReceiptDigest = "" },
		"backend":        func(q *originalClose) { q.BackendGeneration = "other" },
		"runtime":        func(q *originalClose) { q.RuntimeID = "other" },
		"everything off": func(q *originalClose) { *q = originalClose{} },
	} {
		q := exact
		change(&q)
		if err := h.verifyClose(q); !errors.Is(err, errUnavailable) {
			t.Fatal(name, "accepted", err)
		}
	}
	h.open("second")
	if err := h.verifyClose(exact); !errors.Is(err, errUnavailable) {
		t.Fatal("verified while a slot is current", err)
	}
}

func TestVerifyOriginalCloseRefusesWithoutAClose(t *testing.T) {
	h := newHarness(t)
	q := originalClose{ParentID: "parent", OperationID: "close", ReceiptDigest: "digest-close", BackendGeneration: "backend", RuntimeID: "runtime"}
	if err := h.verifyClose(q); !errors.Is(err, errUnavailable) {
		t.Fatal("verified with no Close", err)
	}
}
