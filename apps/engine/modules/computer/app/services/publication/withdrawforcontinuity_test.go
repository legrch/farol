package publication

import (
	"context"
	"errors"
	"math"
	"testing"

	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

const original = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"

var planned = journal.Receipt{EffectID: "withdraw-effect", Digest: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}

func withdrawForContinuity(h *harness, ctx context.Context) (journal.Receipt, error) {
	out, err := h.svc.WithdrawForContinuity(ctx, WithdrawForContinuityCommand{Original: original, Planned: planned})
	if err != nil {
		return journal.Receipt{}, err
	}
	return out.Receipt, nil
}

// The acknowledgement digest is golden: the same bytes as before the move.
func TestWithdrawForContinuityDigestIsGolden(t *testing.T) {
	h := newHarness(t)
	h.svc.activation.Active = true
	ack, err := withdrawForContinuity(h, context.Background())
	want := journal.Receipt{EffectID: "withdraw-effect", Digest: "b3943f0f1439cbe1202bf61a91a98005304c6c15f8808cf640b020d42655c130"}
	if err != nil || ack != want || h.svc.activation.Revision != 1 || h.svc.activation.Active || len(h.claimed) != 1 || h.claimed[0] != "continuity_"+original {
		t.Fatal(ack, err, h.claimed)
	}
	if len(h.snapshots) != 1 || h.snapshots[0] != journal.WithdrawIntent || h.statuses != 0 {
		t.Fatal("protected read", h.snapshots, h.statuses)
	}
}

// Every refusal before the claim leaves the fence and the claim set
// untouched.
func TestWithdrawForContinuityRefusesBeforeTheClaim(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	var none context.Context
	for name, c := range map[string]struct {
		ctx  context.Context
		cmd  WithdrawForContinuityCommand
		edit func(*harness)
	}{
		"nil context":   {none, WithdrawForContinuityCommand{Original: original, Planned: planned}, func(*harness) {}},
		"ended":         {ended, WithdrawForContinuityCommand{Original: original, Planned: planned}, func(*harness) {}},
		"original":      {context.Background(), WithdrawForContinuityCommand{Planned: planned}, func(*harness) {}},
		"effect":        {context.Background(), WithdrawForContinuityCommand{Original: original, Planned: journal.Receipt{Digest: planned.Digest}}, func(*harness) {}},
		"digest":        {context.Background(), WithdrawForContinuityCommand{Original: original, Planned: journal.Receipt{EffectID: planned.EffectID}}, func(*harness) {}},
		"retiring":      {context.Background(), WithdrawForContinuityCommand{Original: original, Planned: planned}, func(h *harness) { h.svc.retiring = true }},
		"snapshot":      {context.Background(), WithdrawForContinuityCommand{Original: original, Planned: planned}, func(h *harness) { h.snapErr = errStatus }},
		"no approval":   {context.Background(), WithdrawForContinuityCommand{Original: original, Planned: planned}, func(h *harness) { h.snapshot.ApprovalPresent = false }},
		"ended at read": {context.Background(), WithdrawForContinuityCommand{Original: original, Planned: planned}, nil},
	} {
		h := newHarness(t)
		ctx := c.ctx
		if c.edit == nil {
			read, stop := context.WithCancel(context.Background())
			ctx, h.afterSnap = read, stop
		} else {
			c.edit(h)
		}
		out, err := h.svc.WithdrawForContinuity(ctx, c.cmd)
		if !errors.Is(err, errUnavailable) || out != nil || len(h.stateHeld) != 0 || h.svc.activation.Revision != 0 || h.svc.unknown {
			t.Fatal(name, out, err)
		}
	}
}

func TestWithdrawForContinuityHoldsTheEffectsGate(t *testing.T) {
	h := newHarness(t)
	var held bool
	h.afterSnap = func() { held = mutexHeld(&h.effects) }
	if _, err := withdrawForContinuity(h, context.Background()); err != nil || !held || mutexHeld(&h.effects) {
		t.Fatal(err, held)
	}
}

// A refused claim withdraws nothing; a withdrawal that fails or ends after
// the claim poisons the root.
func TestWithdrawForContinuityAfterTheClaim(t *testing.T) {
	h := newHarness(t)
	refused := errors.New("claimed")
	h.refuse = refused
	if _, err := withdrawForContinuity(h, context.Background()); !errors.Is(err, refused) || h.svc.activation.Revision != 0 || h.svc.unknown {
		t.Fatal("claim refusal", err)
	}
	h = newHarness(t)
	h.svc.activation.Revision = math.MaxUint64
	if _, err := withdrawForContinuity(h, context.Background()); !errors.Is(err, errUnavailable) || !h.svc.activation.Exhausted || !h.svc.unknown {
		t.Fatal("exhausted", err)
	}
	h = newHarness(t)
	ctx, cancel := context.WithCancel(context.Background())
	h.afterClaim = cancel
	if _, err := withdrawForContinuity(h, ctx); !errors.Is(err, errUnavailable) || !h.svc.unknown || h.svc.activation.Revision != 2 {
		t.Fatal("ended after the claim", err, h.svc.activation.Revision)
	}
}
