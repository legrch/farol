package session

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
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

func (h *harness) verifyClose(q capability.OriginalClose) error {
	return h.service.VerifyOriginalClose(context.Background(), q)
}

func TestVerifyOriginalCloseMatchesOnlyTheExactAcknowledgement(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	if _, err := h.close("close", func(c *connector.CloseCommand) { c.OriginalStopParent = "parent" }); err != nil {
		t.Fatal(err)
	}
	exact := capability.OriginalClose{ParentID: "parent", OperationID: "close", ReceiptDigest: "digest-close", BackendGeneration: "backend", RuntimeID: "runtime"}
	if err := h.verifyClose(exact); err != nil {
		t.Fatal("exact acknowledgement refused", err)
	}
	for name, change := range map[string]func(*capability.OriginalClose){
		"parent":         func(q *capability.OriginalClose) { q.ParentID = "other" },
		"empty parent":   func(q *capability.OriginalClose) { q.ParentID = "" },
		"operation":      func(q *capability.OriginalClose) { q.OperationID = "other" },
		"empty op":       func(q *capability.OriginalClose) { q.OperationID = "" },
		"digest":         func(q *capability.OriginalClose) { q.ReceiptDigest = "digest-other" },
		"empty digest":   func(q *capability.OriginalClose) { q.ReceiptDigest = "" },
		"backend":        func(q *capability.OriginalClose) { q.BackendGeneration = "other" },
		"runtime":        func(q *capability.OriginalClose) { q.RuntimeID = "other" },
		"everything off": func(q *capability.OriginalClose) { *q = capability.OriginalClose{} },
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
	q := capability.OriginalClose{ParentID: "parent", OperationID: "close", ReceiptDigest: "digest-close", BackendGeneration: "backend", RuntimeID: "runtime"}
	if err := h.verifyClose(q); !errors.Is(err, errUnavailable) {
		t.Fatal("verified with no Close", err)
	}
}
