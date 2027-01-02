package ledger

import (
	"context"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

func TestRecoveryReservationHoldsTheLedger(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	if disposition(t, h, false) != ledger.SettledLedger || !reserve(t, h) {
		t.Fatal("settled ledger refused the reservation")
	}
	if disposition(t, h, true) != ledger.SettledLedger || disposition(t, h, false) != ledger.Unavailable {
		t.Fatal("reservation was not the one asked about")
	}
	if reserve(t, h) {
		t.Fatal("ledger reserved twice")
	}
	if refusal, admission, err := h.ledger.admitSettingsEdit(context.Background(), "op", &record{pending: true}); err != nil || refusal != ledger.Reserved || admission != nil || len(h.asked) != 0 {
		t.Fatal("reserved ledger admitted an edit", refusal, err)
	}
	if _, err := h.ledger.releaseRecovery(ctx, releaseRecoveryCommand{Client: identity.ChatGPT}); err != nil {
		t.Fatal(err)
	}
	var state ledger.State
	under(h.ledger, func() { state = h.ledger.state })
	if state.Reserved != "" || state.Frozen || disposition(t, h, false) != ledger.SettledLedger {
		t.Fatal("release froze or kept the ledger", state)
	}
	if refusal, admission, err := h.ledger.admitSettingsEdit(context.Background(), "op", &record{pending: true}); err != nil || admission == nil || refusal != ledger.Admitted {
		t.Fatal("released ledger refused an edit", refusal, err)
	}
}

func TestRecoveryReleaseRequiresTheOwner(t *testing.T) {
	_, records, _ := newRecords(t)
	ctx := t.Context()
	if taken, err := records.ReserveRecovery(ctx, identity.ClaudeLocal); err != nil || !taken {
		t.Fatal(taken, err)
	}
	records.ReleaseRecovery(identity.ChatGPT)
	if d, err := records.RecoveryDisposition(ctx, repoport.RecoveryDispositionParams{
		Client:   identity.ClaudeLocal,
		Reserved: true,
	}); err != nil || d != ledger.SettledLedger {
		t.Fatal("foreign release lost the original reservation", d, err)
	}
	if d, err := records.RecoveryDisposition(ctx, repoport.RecoveryDispositionParams{
		Client:   identity.ChatGPT,
		Reserved: true,
	}); err != nil || d != ledger.Unavailable {
		t.Fatal("another client inherited the reservation", d, err)
	}
	if taken, err := records.ReserveRecovery(ctx, identity.ChatGPT); err != nil || taken {
		t.Fatal("a second recovery replaced the owner", taken, err)
	}
	records.ReleaseRecovery(identity.ClaudeLocal)
	if taken, err := records.ReserveRecovery(ctx, identity.ChatGPT); err != nil || !taken {
		t.Fatal("matching release failed", taken, err)
	}
}
