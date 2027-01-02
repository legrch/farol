package ledger

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/tests/support/refusal"
)

func reserve(t *testing.T, h *harness) bool {
	t.Helper()
	out, err := h.ledger.reserveRecovery(context.Background(), reserveRecoveryCommand{Client: identity.ChatGPT})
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
		"frozen":   {func(h *harness) { under(h.ledger, func() { h.ledger.state.Frozen = true }) }, ledger.Frozen},
		"reserved": {func(h *harness) { under(h.ledger, func() { h.ledger.state.Reserved = identity.ChatGPT }) }, ledger.Reserved},
		"exists":   {func(h *harness) { under(h.ledger, func() { h.ledger.records["op"] = &record{settled: true} }) }, ledger.Exists},
		"exhausted": {func(h *harness) {
			under(h.ledger, func() {
				for i := range ledger.Capacity {
					h.ledger.records[strconv.Itoa(i)] = &record{settled: true}
				}
			})
		}, ledger.Exhausted},
	} {
		h := newHarness(t)
		test.arrange(h)
		var before, after int
		under(h.ledger, func() { before = len(h.ledger.records) })
		answer, admission, err := h.ledger.admitSettingsEdit(context.Background(), "op", &record{pending: true})
		if err != nil || answer != test.want || admission != nil {
			t.Fatal(name, admission, err)
		}
		under(h.ledger, func() { after = len(h.ledger.records) })
		if after != before || h.asked != 0 {
			t.Fatal(name, "refusal changed the ledger or claimed")
		}
	}
}

func TestAdmitSettingsEditRequiresRecord(t *testing.T) {
	h := newHarness(t)
	if _, admission, err := h.ledger.admitSettingsEdit(context.Background(), "op", nil); !errors.Is(err, errNoRecord) || admission != nil || h.asked != 0 {
		t.Fatal(admission, err)
	}
}

// An ID claimed by any other entry point of the same root is refused; the
// record stays settled with the claim's refusal and is never retried.
func TestAdmitSettingsEditSharesTheRootClaimSet(t *testing.T) {
	h := newHarness(t)
	other, err := newBook[*record](Deps{
		Gate:   &probeGate{},
		Claims: h.claims,
		Ready:  (&probe{ready: true}).port(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.claims.Claim(context.Background(), "chat"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := other.admitSettingsEdit(context.Background(), "other", &record{pending: true}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"chat", "other"} {
		r := &record{pending: true}
		_, admission, err := h.ledger.admitSettingsEdit(context.Background(), id, r)
		if !refusal.Is(err, workspace.Unavailable()) || admission != nil {
			t.Fatal(id, "claimed again through a second claim set", admission, err)
		}
		var kept *record
		under(h.ledger, func() { kept = h.ledger.records[id] })
		if kept != r || r.pending || !r.settled || r.failure != err {
			t.Fatal(id, "refused claim left no settled failure", r)
		}
		if again, retry, err := h.ledger.admitSettingsEdit(context.Background(), id, &record{pending: true}); err != nil || again != ledger.Exists || retry != nil {
			t.Fatal(id, "refused attempt was retried", again, err)
		}
	}
	if !h.spent("chat") || !h.spent("other") {
		t.Fatal("claim set", h.asked)
	}
}

// After a revocation an admitted record settles as the claim's refusal and
// its ID stays consumed in the ledger.
func TestAdmitSettingsEditAfterRevocationIsNeverRetried(t *testing.T) {
	h := newHarness(t)
	h.revoked = true
	r := &record{pending: true}
	if _, admission, err := h.ledger.admitSettingsEdit(context.Background(), "op", r); !refusal.Is(err, workspace.Unavailable()) || admission != nil || r.pending || !r.settled {
		t.Fatal(admission, err, r)
	}
	h.revoked = false
	if answer, admission, err := h.ledger.admitSettingsEdit(context.Background(), "op", &record{pending: true}); err != nil || answer != ledger.Exists {
		t.Fatal("unknown attempt was retried", admission, err)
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
			_, admission, err := h.ledger.admitSettingsEdit(context.Background(), "op", &record{pending: true})
			h.gate.after, h.root.after = nil, nil
			admitted := err == nil && admission != nil
			if admitted && reserved {
				t.Fatalf("%s release %d: admission and recovery reservation both succeeded", gate, k)
			}
			if !admitted && !reserved {
				t.Fatalf("%s release %d: neither succeeded: %v %v", gate, k, admission, err)
			}
		}
	}
}
