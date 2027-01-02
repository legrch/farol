package command

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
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
	_, err = command.Run(ctx, capability.CommandRun{Process: h.owned.S})
	if commandfixture.FailureOf(t, err).Code != "PROCESS_UNAVAILABLE" || h.owned.R.Calls != 0 {
		t.Fatal("dispatched over a blocked ledger", err)
	}
	over("blocked", true)
	h.l.State.Reserved = identity.ClaudeLocal

	command, p = begin("operation")
	handle, err := command.Run(ctx, capability.CommandRun{Process: h.owned.S, KeepOpen: true})
	if err != nil || handle != "owned-child" || h.owned.Launch.Calls != 1 {
		t.Fatal(handle, err)
	}
	<-p.CollectionDone()
	h.l.With(func(repo.LedgerHeld[*Attempt]) {
		if p.handle != handle || p.inputOpen || p.startedAt == 0 {
			t.Error("the child was not kept", p.handle, p.inputOpen)
		}
	})
}
