package session

import (
	"context"
	"errors"
	"testing"
)

func (g guardDouble) Close() { g.calls.add("guard close") }

func (t *transportDouble) Close(context.Context) error {
	t.calls.add("transport close")
	if t.onClose != nil {
		t.onClose()
	}
	return t.closeErr
}

func TestVerifyOriginalCloseMatchesOnlyTheExactAcknowledgement(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	if _, err := h.close("close", func(c *CloseCommand) { c.OriginalStopParent = "parent" }); err != nil {
		t.Fatal(err)
	}
	exact := VerifyOriginalCloseQuery{ParentID: "parent", OperationID: "close", ReceiptDigest: "digest-close", BackendGeneration: "backend", RuntimeID: "runtime"}
	if _, err := h.service.VerifyOriginalClose(context.Background(), exact); err != nil {
		t.Fatal("exact acknowledgement refused", err)
	}
	for name, change := range map[string]func(*VerifyOriginalCloseQuery){
		"parent":         func(q *VerifyOriginalCloseQuery) { q.ParentID = "other" },
		"empty parent":   func(q *VerifyOriginalCloseQuery) { q.ParentID = "" },
		"operation":      func(q *VerifyOriginalCloseQuery) { q.OperationID = "other" },
		"empty op":       func(q *VerifyOriginalCloseQuery) { q.OperationID = "" },
		"digest":         func(q *VerifyOriginalCloseQuery) { q.ReceiptDigest = "digest-other" },
		"empty digest":   func(q *VerifyOriginalCloseQuery) { q.ReceiptDigest = "" },
		"backend":        func(q *VerifyOriginalCloseQuery) { q.BackendGeneration = "other" },
		"runtime":        func(q *VerifyOriginalCloseQuery) { q.RuntimeID = "other" },
		"everything off": func(q *VerifyOriginalCloseQuery) { *q = VerifyOriginalCloseQuery{} },
	} {
		q := exact
		change(&q)
		if _, err := h.service.VerifyOriginalClose(context.Background(), q); !errors.Is(err, errUnavailable) {
			t.Fatal(name, "accepted", err)
		}
	}
	h.open("second")
	if _, err := h.service.VerifyOriginalClose(context.Background(), exact); !errors.Is(err, errUnavailable) {
		t.Fatal("verified while a slot is current", err)
	}
}

func TestVerifyOriginalCloseRefusesWithoutAClose(t *testing.T) {
	h := newHarness(t)
	q := VerifyOriginalCloseQuery{ParentID: "parent", OperationID: "close", ReceiptDigest: "digest-close", BackendGeneration: "backend", RuntimeID: "runtime"}
	if _, err := h.service.VerifyOriginalClose(context.Background(), q); !errors.Is(err, errUnavailable) {
		t.Fatal("verified with no Close", err)
	}
}
