package handoff

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

func TestExactChainAndOneShotProof(t *testing.T) {
	s, m, p := terminated(t)
	next, err := consumeOnce(s, context.Background(), p, consumption())
	if err != nil {
		t.Fatal(err)
	}
	if next.Scope() != consumption().Next || m.head.Record.Stage != handoff.Consumed || m.calls != 4 {
		t.Fatal("missing durable consumption")
	}
	if _, err = consumeOnce(s, context.Background(), p, consumption()); !errors.Is(err, Refused) {
		t.Fatal("consumption replay", err)
	}
	calls := 0
	if err = next.WithRetirement(context.Background(), func(r *journal.RetirementReceipt) error {
		calls++
		if !journal.SameRetirement(r.Write, receipt(binding()).Write) || r.PublicationDigest != p.ReceiptDigest {
			t.Fatal("origin changed")
		}
		r.Write.Scope.ProfileID = "mutated"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err = next.WithRetirement(context.Background(), func(*journal.RetirementReceipt) error { calls++; return nil }); !errors.Is(err, Refused) || calls != 1 {
		t.Fatal("proof replay", err)
	}
}
