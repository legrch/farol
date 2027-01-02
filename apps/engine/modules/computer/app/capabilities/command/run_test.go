package command

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/tests/support/commandfixture"
)

func TestAStartedAttemptIsFinishedOnEveryPath(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	begin := func(operation string) (*started, *Attempt) {
		t.Helper()
		out, err := h.capability().Begin(ctx, attempted(h, operation))
		if err != nil {
			t.Fatal(err)
		}
		return out.(*started), h.l.Records[operation].Attempt
	}
	over := func(operation string, settled bool) {
		t.Helper()
		if r := h.l.Records[operation]; r.Pending || r.Settled != settled || r.Attempt.endStart != nil {
			t.Fatal(operation, r)
		}
	}
	command, p := begin("refused")
	command.Refuse(refuse("PROCESS_UNAVAILABLE"))
	over("refused", true)
	<-p.CollectionDone()

	command, p = begin("unreserved")
	_, err := command.Originate(commandfixture.Scope())
	if commandfixture.FailureOf(t, err).Code != "PROCESS_UNAVAILABLE" || p.execution.Origin != commandfixture.Scope() {
		t.Fatal("a journal without a reservation", err)
	}
	over("unreserved", true)

	command, _ = begin("blocked")
	h.l.State.Reserved = identity.ChatGPT
	_, err = command.Run(ctx, capabilityport.RunParams{Process: h.owned.S})
	if commandfixture.FailureOf(t, err).Code != "PROCESS_UNAVAILABLE" || h.owned.R.Calls != 0 {
		t.Fatal("dispatched over a blocked ledger", err)
	}
	over("blocked", true)
	h.l.State.Reserved = identity.ClaudeLocal

	command, p = begin("operation")
	handle, err := command.Run(ctx, capabilityport.RunParams{
		Process:  h.owned.S,
		KeepOpen: true,
	})
	if err != nil || handle != "owned-child" || h.owned.Launch.Calls != 1 {
		t.Fatal(handle, err)
	}
	<-p.CollectionDone()
	h.l.WithGate(func(repoport.LedgerHeld[*Attempt]) {
		if p.handle != handle || p.inputOpen || p.startedAt == 0 {
			t.Error("the child was not kept", p.handle, p.inputOpen)
		}
	})
}

func TestOriginateRefusesAnotherClientBeforeReservation(t *testing.T) {
	h := newHarness(t)
	h.journal = &commandfixture.Journal{Reservation: h.owned.R}
	start, err := h.capability().Begin(t.Context(), attempted(h, "operation"))
	if err != nil {
		t.Fatal(err)
	}
	h.slot.Served.Client = identity.ClaudeLocal
	p := h.l.Records["operation"].Attempt
	if p.Client() != identity.ChatGPT {
		t.Error("the slot changed the admission")
	}
	scope := commandfixture.Scope()
	scope.Host.Client = identity.ClaudeLocal
	scope.ConnectionID = scope.Host.ConnectionID()
	reservation, err := start.Originate(scope)
	if reservation != nil || err == nil || p.Client() != identity.ChatGPT || p.execution.Origin.Host.Client != "" {
		t.Fatal("foreign origin changed the attempt", reservation, err, p.Client())
	}
	if commandfixture.FailureOf(t, err).Code != "PROCESS_UNAVAILABLE" || h.l.Records["operation"].Pending {
		t.Fatal("the refused admission stayed pending", err)
	}
}

func TestDispatchFinishesUnderItsOwnDrainMark(t *testing.T) {
	for _, owner := range []identity.Client{identity.ChatGPT, identity.ClaudeLocal} {
		h := newHarness(t)
		start, err := h.capability().Begin(t.Context(), attempted(h, "operation"))
		if err != nil {
			t.Fatal(err)
		}
		h.owned.Launch.After = func() {
			h.l.WithGate(func(held repoport.LedgerHeld[*Attempt]) {
				batch := collectDrain(held, owner)
				if len(batch.preparing) != 0 && owner != identity.ChatGPT {
					t.Error("a foreign drain selected the pending dispatch")
				}
			})
		}
		_, err = start.Run(t.Context(), capabilityport.RunParams{Process: h.owned.S})
		<-h.l.Records["operation"].Attempt.CollectionDone()
		if owner == identity.ChatGPT {
			commandfixture.Unknown(t, err)
			if h.owned.Child.Cancels != 1 {
				t.Fatal("late child missed its own drain")
			}
		} else if err != nil || h.owned.Child.Cancels != 0 {
			t.Fatal("another client's drain stopped the child", err)
		}
	}
}
