package command

import (
	"context"
	"errors"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/tests/support/commandfixture"
)

// attempted is the admission of one command of the harness's slot.
func attempted(h *harness, operation string) capabilityport.CommandAttempt {
	return capabilityport.CommandAttempt{
		OperationID: operation,
		Participant: "participant",
		Generation:  4,
		Owner:       h.slot,
		End:         func() {},
	}
}

func TestBeginAdmitsOnceAndFinishesARefusedClaim(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	if _, err := h.capability().Begin(ctx, attempted(h, "operation")); err != nil {
		t.Fatal(err)
	}
	if r := h.l.Records["operation"]; !r.Pending || r.Attempt.endStart == nil || len(h.l.Claims) != 1 {
		t.Fatal("not admitted once", r)
	}
	_, err := h.capability().Begin(ctx, attempted(h, "operation"))
	if f := commandfixture.FailureOf(t, err); !f.Unknown || len(h.l.Claims) != 1 {
		t.Fatal("a consumed operation ID was admitted again", f)
	}
	h.l.Claim = errors.New("claimed")
	started, err := h.capability().Begin(ctx, attempted(h, "another"))
	r := h.l.Records["another"]
	if started != nil || !errors.Is(err, h.l.Claim) || r.Pending || !r.Settled || r.Attempt.endStart != nil {
		t.Fatal("a refused claim left the record", err, r)
	}
	select {
	case <-r.Attempt.CollectionDone():
	default:
		t.Fatal("a refused claim left a collector")
	}
	h.journal = nil
	_, err = h.capability().Begin(ctx, attempted(h, "third"))
	if commandfixture.FailureOf(t, err).Code != "PROCESS_UNAVAILABLE" || h.l.Records["third"] != nil {
		t.Fatal("admitted without a journal", err)
	}
}
