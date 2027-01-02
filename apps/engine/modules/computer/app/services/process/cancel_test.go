package process

import (
	"context"
	"errors"
	"testing"

	commandcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/tests/support/commandfixture"
)

// cancelFixture is a settled command of the harness's slot whose collector has
// ended.
func cancelFixture(t *testing.T) (*connectorHarness, *commandcap.Attempt, CancelProcessCommand) {
	t.Helper()
	h := newConnectorHarness(t)
	f := commandfixture.NewOwned(t, nil, nil, true)
	child := holding(t, f.S)
	p, err := h.run(t, "operation", false, child, nil)
	if err != nil {
		t.Fatal(err)
	}
	h.l.WithGate(func(held repoport.LedgerHeld[*commandcap.Attempt]) {
		held.Settle(repoport.SettleParams{
			ID:      "operation",
			Settled: true,
		})
	})
	child.verdict <- errors.New("collected")
	<-p.CollectionDone()
	return h, p, CancelProcessCommand{
		CancelOperationID: "cancel",
		OperationID:       "operation",
		Handle:            "owned-child",
	}
}

func TestCancelControlsOnlyTheOriginalSlot(t *testing.T) {
	h, p, cmd := cancelFixture(t)
	other := *h.slot
	other.Id = 2
	// The host reopened as it was: only the slot itself tells them apart.
	if other.Host() != h.slot.Host() {
		t.Fatal("the replacement is not of the same host")
	}
	if _, err := For(h.c, &other, nil).CancelProcess(context.Background(), cmd); commandfixture.FailureOf(t, err).Code != "PROCESS_CONTROL_LIFETIME_MISMATCH" || len(h.l.Claims) != 0 {
		t.Fatal("a replacement slot adopted the control handle")
	}
	out, err := For(h.c, h.slot, nil).CancelProcess(context.Background(), cmd)
	if err != nil || out.Status != process.CancelStatusRequested || len(h.l.Claims) != 1 || h.facts(p).Busy || h.facts(p).Unknown || !h.l.Records["operation"].Settled {
		t.Fatal("current cancel", out, err)
	}
}

func TestCancelRefusalsConsumeNoControl(t *testing.T) {
	h, p, cmd := cancelFixture(t)
	h.l.Claim = errors.New("claimed")
	if _, err := For(h.c, h.slot, nil).CancelProcess(context.Background(), cmd); err == nil || h.facts(p).Busy || h.facts(p).Unknown || !h.l.Records["operation"].Settled {
		t.Fatal("refused claim consumed control", err)
	}
	stale := true
	h.slot.Stale = &stale
	if _, err := For(h.c, h.slot, nil).CancelProcess(context.Background(), cmd); commandfixture.FailureOf(t, err).Code != "PROCESS_UNAVAILABLE" || p.Process().Busy {
		t.Fatal("withdrawn slot reached the child")
	}
	cmd.CancelOperationID = cmd.OperationID
	if _, err := For(h.c, h.slot, nil).CancelProcess(context.Background(), cmd); commandfixture.FailureOf(t, err).Code != "PROCESS_INPUT_INVALID" {
		t.Fatal("cancel reused the original ID")
	}
}

func TestFullCancelLosesSlotBeforeStop(t *testing.T) {
	h, p, pipe := liveFull(t)
	stale, withdraw := false, true
	h.slot.Stale = &stale
	h.d.Claim = consumeStub(func(string) error { stale = withdraw; return nil })
	on := For(New(h.d), h.slot, nil)
	_, err := on.CancelProcess(t.Context(), CancelProcessCommand{
		OperationID:       "operation",
		CancelOperationID: "stop",
		Handle:            pipe.Handle(),
	})
	if err == nil || pipe.Cancels != 0 || h.facts(p).Unknown {
		t.Fatal("withdrawn slot reached stop", err, pipe.Cancels)
	}
	// The claim was released: the next cancel of the current slot reaches the
	// child.
	stale, withdraw = false, false
	if _, err := on.CancelProcess(t.Context(), CancelProcessCommand{
		OperationID:       "operation",
		CancelOperationID: "stop-again",
		Handle:            pipe.Handle(),
	}); err != nil || pipe.Cancels != 1 {
		t.Fatal("the withdrawn cancel kept its claim", err, pipe.Cancels)
	}
}
