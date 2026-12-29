package operation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// The record is inserted before the claim, and the claim runs with the
// ledger gate released: lock order is root before ledger.
func TestAdmitSettingsEditInsertsThenClaimsOutsideLedgerGate(t *testing.T) {
	h := newHarness(t)
	r := &record{pending: true}
	seen := false
	h.claims.revoked = func() bool {
		if h.gate.held.Load() {
			t.Error("claim under the ledger gate")
		}
		seen = LedgerFixtureOf(h.ledger).Records()["op"] == r && r.pending
		return false
	}
	out, err := admit(h, "op", r)
	if err != nil || out.Refusal != ledger.Admitted || out.Admission == nil || !seen {
		t.Fatal("claim ran before the pending record was inserted", out, err, seen)
	}
	if FixtureOf(h.claims).State("op") != fence.Pending {
		t.Fatal("admission did not claim")
	}
	if _, err := out.Admission.Finish(context.Background(), FinishCommand[*record]{Outcome: ledger.Outcome{Settled: true}}); err != nil || r.pending || !r.settled {
		t.Fatal(err, r)
	}
}

func TestAdmissionFinishesOnce(t *testing.T) {
	h := newHarness(t)
	r := &record{pending: true}
	out, err := admit(h, "op", r)
	if err != nil {
		t.Fatal(err)
	}
	failure := errors.New("unsettled")
	retained := false
	if _, err := out.Admission.Finish(context.Background(), FinishCommand[*record]{Outcome: ledger.Outcome{Failure: failure},
		Retain: func(got *record) {
			if !h.gate.held.Load() || got != r || !r.pending {
				t.Error("retain ran outside the gate or after the outcome")
			}
			r.owner, retained = "contract", true
		}}); err != nil {
		t.Fatal(err)
	}
	if !retained || r.pending || r.settled || r.failure != failure || r.owner != "contract" {
		t.Fatal(r)
	}
	if _, err := out.Admission.Finish(context.Background(), FinishCommand[*record]{Outcome: ledger.Outcome{Settled: true}}); !errors.Is(err, errFinished) || r.settled {
		t.Fatal("second finish changed the outcome", err, r)
	}
}

// An unsettled outcome is never retryable: a repeat of its ID is refused by
// the ledger itself and its record keeps the original outcome.
func TestAdmitSettingsEditNeverRetriesUnsettledOutcome(t *testing.T) {
	h := newHarness(t)
	r := &record{pending: true}
	out, err := admit(h, "op", r)
	if err != nil || out.Admission == nil {
		t.Fatal(out, err)
	}
	lost := errors.New("outcome unknown")
	if _, err := out.Admission.Finish(context.Background(), FinishCommand[*record]{Outcome: ledger.Outcome{Failure: lost}}); err != nil {
		t.Fatal(err)
	}
	again, err := admit(h, "op", &record{pending: true})
	if err != nil || again.Refusal != ledger.Exists || again.Admission != nil {
		t.Fatal("unknown outcome was retried", again, err)
	}
	if LedgerFixtureOf(h.ledger).Records()["op"] != r || r.pending || r.settled || r.failure != lost || FixtureOf(h.claims).Len() != 1 {
		t.Fatal("repeat changed the unknown record", r)
	}
}
