package operation

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

func admit(h *harness, id string, r *record) (*AdmitSettingsEditResult[*record], error) {
	return h.ledger.AdmitSettingsEdit(context.Background(), AdmitSettingsEditCommand[*record]{OperationID: id, Record: r})
}

func reserve(t *testing.T, h *harness) bool {
	t.Helper()
	out, err := h.ledger.ReserveRecovery(context.Background(), ReserveRecoveryCommand{})
	if err != nil {
		t.Fatal(err)
	}
	return out.Reserved
}

// Every refusal leaves the ledger and the claim set as they were.
func TestAdmitSettingsEditRefusesWithoutRecordOrClaim(t *testing.T) {
	for name, test := range map[string]struct {
		arrange func(*harness)
		want    ledger.Refusal
	}{
		"frozen":   {func(h *harness) { LedgerFixtureOf(h.ledger).State().Frozen = true }, ledger.Frozen},
		"reserved": {func(h *harness) { LedgerFixtureOf(h.ledger).State().Reserved = true }, ledger.Reserved},
		"staging":  {func(h *harness) { h.staging.pending = true }, ledger.Staging},
		"exists":   {func(h *harness) { LedgerFixtureOf(h.ledger).Records()["op"] = &record{settled: true} }, ledger.Exists},
		"exhausted": {func(h *harness) {
			for i := range ledger.Capacity {
				LedgerFixtureOf(h.ledger).Records()[strconv.Itoa(i)] = &record{settled: true}
			}
		}, ledger.Exhausted},
	} {
		h := newHarness(t)
		test.arrange(h)
		before := len(LedgerFixtureOf(h.ledger).Records())
		out, err := admit(h, "op", &record{pending: true})
		if err != nil || out.Refusal != test.want || out.Admission != nil {
			t.Fatal(name, out, err)
		}
		if len(LedgerFixtureOf(h.ledger).Records()) != before || FixtureOf(h.claims).Len() != 0 {
			t.Fatal(name, "refusal changed the ledger or claimed")
		}
	}
}

func TestAdmitSettingsEditRequiresRecord(t *testing.T) {
	h := newHarness(t)
	if out, err := admit(h, "op", nil); !errors.Is(err, errNoRecord) || out != nil || FixtureOf(h.claims).Len() != 0 {
		t.Fatal(out, err)
	}
}

// An ID claimed by any other entry point of the same root is refused; the
// record stays settled with the claim's refusal and is never retried.
func TestAdmitSettingsEditSharesTheRootClaimSet(t *testing.T) {
	h := newHarness(t)
	other, err := NewLedger[*record](LedgerDependencies{Gate: &probeGate{}, Claims: h.claims, Staging: (&staging{ready: true, parent: "settled"}).ports()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.claims.Claim(context.Background(), ClaimCommand{OperationID: "chat"}); err != nil {
		t.Fatal(err)
	}
	if _, err := other.AdmitSettingsEdit(context.Background(), AdmitSettingsEditCommand[*record]{OperationID: "other", Record: &record{pending: true}}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"chat", "other"} {
		r := &record{pending: true}
		out, err := admit(h, id, r)
		if !errors.Is(err, errUnavailable) || out != nil {
			t.Fatal(id, "claimed again through a second claim set", out, err)
		}
		if LedgerFixtureOf(h.ledger).Records()[id] != r || r.pending || !r.settled || r.failure != err {
			t.Fatal(id, "refused claim left no settled failure", r)
		}
		if again, err := admit(h, id, &record{pending: true}); err != nil || again.Refusal != ledger.Exists {
			t.Fatal(id, "refused attempt was retried", again, err)
		}
	}
	if FixtureOf(h.claims).Len() != 2 {
		t.Fatal("claim set", FixtureOf(h.claims).Len())
	}
}

// After a revocation an admitted record settles as the claim's refusal and
// its ID stays consumed in the ledger.
func TestAdmitSettingsEditAfterRevocationIsNeverRetried(t *testing.T) {
	h := newHarness(t)
	h.revoked = true
	r := &record{pending: true}
	if out, err := admit(h, "op", r); !errors.Is(err, errUnavailable) || out != nil || r.pending || !r.settled {
		t.Fatal(out, err, r)
	}
	h.revoked = false
	if out, err := admit(h, "op", &record{pending: true}); err != nil || out.Refusal != ledger.Exists {
		t.Fatal("unknown attempt was retried", out, err)
	}
}

// R11: settings admission and recovery reservation are one decision. A
// reservation attempted after every release of either gate during an
// admission must never succeed together with it: the admission's recheck and
// insert share one critical section.
func TestAdmitSettingsEditAndRecoveryReservationNeverBothSucceed(t *testing.T) {
	for k := 1; k <= 4; k++ {
		for _, gate := range []string{"ledger", "root"} {
			h := newHarness(t)
			reserved := false
			hook := func(n int) {
				if n == k {
					reserved = reserve(t, h)
				}
			}
			if gate == "ledger" {
				h.gate.after = hook
			} else {
				h.root.after = hook
			}
			out, err := admit(h, "op", &record{pending: true})
			h.gate.after, h.root.after = nil, nil
			admitted := err == nil && out.Admission != nil
			if admitted && reserved {
				t.Fatalf("%s release %d: admission and recovery reservation both succeeded", gate, k)
			}
			if !admitted && !reserved {
				t.Fatalf("%s release %d: neither succeeded: %v %v", gate, k, out, err)
			}
		}
	}
}
