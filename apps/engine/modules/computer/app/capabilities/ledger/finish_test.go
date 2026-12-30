package ledger

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// The record is inserted before the claim, and the claim runs with the
// ledger gate released: lock order is root before ledger.
func TestAdmitSettingsEditInsertsThenClaimsOutsideLedgerGate(t *testing.T) {
	h := newHarness(t)
	r := &record{pending: true}
	seen := false
	h.onRevoked = func() {
		if h.gate.held.Load() {
			t.Error("claim under the ledger gate")
		}
		seen = LedgerFixtureOf(h.ledger).Records()["op"] == r && r.pending
	}
	refusal, admission, err := h.ledger.admitSettingsEdit(context.Background(), "op", r)
	if err != nil || refusal != ledger.Admitted || admission == nil || !seen {
		t.Fatal("claim ran before the pending record was inserted", admission, err, seen)
	}
	if claim.FixtureOf(h.claims).State("op") != fence.Pending {
		t.Fatal("admission did not claim")
	}
	if err := admission.finish(ledger.Outcome{Settled: true}, nil); err != nil || r.pending || !r.settled {
		t.Fatal(err, r)
	}
}

func TestAdmissionFinishesOnce(t *testing.T) {
	h := newHarness(t)
	r := &record{pending: true}
	_, admission, err := h.ledger.admitSettingsEdit(context.Background(), "op", r)
	if err != nil {
		t.Fatal(err)
	}
	failure := errors.New("unsettled")
	retained := false
	if err := admission.finish(ledger.Outcome{Failure: failure}, func(got *record) {
		if !h.gate.held.Load() || got != r || !r.pending {
			t.Error("retain ran outside the gate or after the outcome")
		}
		r.owner, retained = "contract", true
	}); err != nil {
		t.Fatal(err)
	}
	if !retained || r.pending || r.settled || r.failure != failure || r.owner != "contract" {
		t.Fatal(r)
	}
	if err := admission.finish(ledger.Outcome{Settled: true}, nil); !errors.Is(err, errFinished) || r.settled {
		t.Fatal("second finish changed the outcome", err, r)
	}
}

// An unsettled outcome is never retryable: a repeat of its ID is refused by
// the ledger itself and its record keeps the original outcome.
func TestAdmitSettingsEditNeverRetriesUnsettledOutcome(t *testing.T) {
	h := newHarness(t)
	r := &record{pending: true}
	_, admission, err := h.ledger.admitSettingsEdit(context.Background(), "op", r)
	if err != nil || admission == nil {
		t.Fatal(admission, err)
	}
	lost := errors.New("outcome unknown")
	if err := admission.finish(ledger.Outcome{Failure: lost}, nil); err != nil {
		t.Fatal(err)
	}
	again, retry, err := h.ledger.admitSettingsEdit(context.Background(), "op", &record{pending: true})
	if err != nil || again != ledger.Exists || retry != nil {
		t.Fatal("unknown outcome was retried", again, err)
	}
	if LedgerFixtureOf(h.ledger).Records()["op"] != r || r.pending || r.settled || r.failure != lost || claim.FixtureOf(h.claims).Len() != 1 {
		t.Fatal("repeat changed the unknown record", r)
	}
}
