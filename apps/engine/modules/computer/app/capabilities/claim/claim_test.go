package claim

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/tests/support/refusal"
)

func TestClaimConsumesEachIDOnce(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	if err := h.claims.Claim(ctx, "op"); err != nil {
		t.Fatal(err)
	}
	if err := h.claims.Claim(ctx, "op"); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("claimed twice", err)
	}
	for _, id := range []string{"", "invalid id"} {
		if err := h.claims.Claim(ctx, id); !refusal.Is(err, workspace.Unavailable()) {
			t.Fatal("invalid ID claimed", id)
		}
	}
	f := h.claims.claimed
	if !errors.Is(f.Claim("op"), fence.ErrReused) || f.Claim("invalid") != nil {
		t.Fatal("claim set")
	}
}

// A revocation refuses every later claim, fresh IDs included, and records
// none of them: a revoked root never mints work it could not settle.
func TestClaimAfterRevocationRefusesWithoutRecording(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	if err := h.claims.Claim(ctx, "before"); err != nil {
		t.Fatal(err)
	}
	h.revoked = true
	for _, id := range []string{"before", "after"} {
		if err := h.claims.Claim(ctx, id); !refusal.Is(err, workspace.Unavailable()) {
			t.Fatal("revoked root claimed", id)
		}
	}
	if f := h.claims.claimed; !errors.Is(f.Claim("before"), fence.ErrReused) || f.Claim("after") != nil {
		t.Fatal("revoked claim was recorded")
	}
}

// The claim is one decision under the root gate: while it is held no claim
// runs, so a revocation decided under it is seen by every later claim.
func TestClaimWaitsForRootGate(t *testing.T) {
	h := newHarness(t)
	h.root.Lock()
	var err error
	blocked(t, h.root, func() { err = h.claims.Claim(context.Background(), "op") }, func() {
		h.revoked = true
		h.root.Unlock()
	})
	if !refusal.Is(err, workspace.Unavailable()) || h.claims.claimed.Claim("op") != nil {
		t.Fatal("claim crossed a revocation held under the root gate", err)
	}
}

func TestAdmissionBarIsReadInsideTheClaimGate(t *testing.T) {
	h := newHarness(t)
	barred := func() bool {
		if !h.root.held.Load() {
			t.Fatal("bar read outside the claim gate")
		}
		return true
	}
	h.claims.bar = barStub(barred)
	if ok, err := h.claims.AdmitOperation("op"); ok || err != nil {
		t.Fatal("barred claim", ok, err)
	}
	if err := h.claims.Claim(t.Context(), "op"); err != nil {
		t.Fatal("ordinary claim", err)
	}
}
