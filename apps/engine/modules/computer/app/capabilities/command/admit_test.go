package command

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/tests/support/commandfixture"
)

func TestAdmitRequiresSettlementAndAConfirmedWithdrawal(t *testing.T) {
	h := newHarness(t)
	c := h.capability()
	start, err := c.Begin(t.Context(), claudeAttempt(h, "pending"))
	if err != nil {
		t.Fatal(err)
	}
	commandfixture.Unknown(t, c.Admit(identity.ClaudeLocal))
	start.Refuse(refuse("PROCESS_UNAVAILABLE"))
	if err := c.Withdraw(t.Context(), identity.ClaudeLocal); err != nil {
		t.Fatal(err)
	}
	if err := c.Admit(identity.ClaudeLocal); err != nil {
		t.Fatal(err)
	}
	next, err := c.Begin(t.Context(), claudeAttempt(h, "next"))
	if err != nil {
		t.Fatal(err)
	}
	next.Refuse(refuse("PROCESS_UNAVAILABLE"))
	if err := c.DrainProcesses(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, client := range []identity.Client{identity.ClaudeLocal, identity.ChatGPT} {
		commandfixture.Unknown(t, c.Admit(client))
		if !h.l.State.DrainingFor(client) {
			t.Fatal("admission undid retirement", client)
		}
	}
}

func TestAdmitAndWithdrawRequireAKnownClientAndLedger(t *testing.T) {
	h := newHarness(t)
	for _, service := range []*Capability{New(Deps{}), rootOver(h, &rootRecords{})} {
		commandfixture.Unknown(t, service.Withdraw(t.Context(), identity.ClaudeLocal))
		commandfixture.Unknown(t, service.Admit(identity.ClaudeLocal))
	}
	c := h.capability()
	commandfixture.Unknown(t, c.Withdraw(t.Context(), "unknown"))
	commandfixture.Unknown(t, c.Admit("unknown"))
	if h.l.State.DrainingFor("") {
		t.Fatal("an invalid client closed admission")
	}
}
