package operation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
)

func TestNewRequiresEveryPort(t *testing.T) {
	full := Dependencies{Gate: &probeGate{}, Revoked: func() bool { return false }, Valid: func(string) bool { return true }, Unavailable: func() error { return errUnavailable }}
	for name, d := range map[string]Dependencies{
		"gate":        {Revoked: full.Revoked, Valid: full.Valid, Unavailable: full.Unavailable},
		"revoked":     {Gate: full.Gate, Valid: full.Valid, Unavailable: full.Unavailable},
		"valid":       {Gate: full.Gate, Revoked: full.Revoked, Unavailable: full.Unavailable},
		"unavailable": {Gate: full.Gate, Revoked: full.Revoked, Valid: full.Valid},
	} {
		if s, err := New(d); !errors.Is(err, ErrDependencies) || s != nil {
			t.Fatal(name, err)
		}
	}
	if s, err := New(full); err != nil || s == nil {
		t.Fatal(err)
	}
}

func TestClaimConsumesEachIDOnce(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	if out, err := h.claims.Claim(ctx, ClaimCommand{OperationID: "op"}); err != nil || out == nil {
		t.Fatal(out, err)
	}
	if out, err := h.claims.Claim(ctx, ClaimCommand{OperationID: "op"}); !errors.Is(err, errUnavailable) || out != nil {
		t.Fatal("claimed twice", out, err)
	}
	for _, id := range []string{"", "invalid"} {
		if _, err := h.claims.Claim(ctx, ClaimCommand{OperationID: id}); !errors.Is(err, errUnavailable) {
			t.Fatal("invalid ID claimed", id)
		}
	}
	f := FixtureOf(h.claims)
	if f.Len() != 1 || f.State("op") != fence.Pending || f.State("invalid") != fence.Absent {
		t.Fatal("claim set", f.Len())
	}
}

// A revocation refuses every later claim, fresh IDs included, and records
// none of them: a revoked root never mints work it could not settle.
func TestClaimAfterRevocationRefusesWithoutRecording(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	if _, err := h.claims.Claim(ctx, ClaimCommand{OperationID: "before"}); err != nil {
		t.Fatal(err)
	}
	h.revoked = true
	for _, id := range []string{"before", "after"} {
		if _, err := h.claims.Claim(ctx, ClaimCommand{OperationID: id}); !errors.Is(err, errUnavailable) {
			t.Fatal("revoked root claimed", id)
		}
	}
	if f := FixtureOf(h.claims); f.Len() != 1 || f.State("after") != fence.Absent {
		t.Fatal("revoked claim was recorded")
	}
}

// The claim is one decision under the root gate: while it is held no claim
// runs, so a revocation decided under it is seen by every later claim.
func TestClaimWaitsForRootGate(t *testing.T) {
	h := newHarness(t)
	h.root.Lock()
	var err error
	blocked(t, h.root, func() { _, err = h.claims.Claim(context.Background(), ClaimCommand{OperationID: "op"}) }, func() {
		h.revoked = true
		h.root.Unlock()
	})
	if !errors.Is(err, errUnavailable) || FixtureOf(h.claims).Len() != 0 {
		t.Fatal("claim crossed a revocation held under the root gate", err)
	}
}
