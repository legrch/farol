package registry

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

func agent(phase registry.AgentPhase) *registry.AgentSummary {
	return &registry.AgentSummary{
		Presence: registry.Reported, Phase: phase, WorkspaceID: "workspace",
		Delivery: registry.DeliveryNone, Enforcement: registry.EnforcementNone,
	}
}

func TestObserveTakesOneFactAtATime(t *testing.T) {
	w := opened(t)
	w.thread("t")
	observe := func(cmd ObserveCommand) Task {
		t.Helper()
		cmd.ID, cmd.TurnID = "t", w.turnOf("t")
		return *must[*ObserveResult](t)(w.s.Observe(background, cmd)).Task
	}
	failed, loaded := false, true
	idle, running := registry.ActivityIdle, registry.ActivityRunning
	// The thread's first turn is open: an idle page does not end it.
	if got := observe(ObserveCommand{Activity: &idle}).Lifecycle; got != registry.Running {
		t.Fatal(got)
	}
	w.settle("t", 1, registry.TurnCompleted)
	if got := observe(ObserveCommand{Opened: &failed}).Lifecycle; got != registry.Failed {
		t.Fatal(got)
	}
	if got := observe(ObserveCommand{Opened: &loaded}).Lifecycle; got != registry.Idle {
		t.Fatal(got)
	}
	if got := observe(ObserveCommand{Activity: &running}).Lifecycle; got != registry.Running {
		t.Fatal(got)
	}
	if got := observe(ObserveCommand{Activity: &idle}).Lifecycle; got != registry.Completed {
		t.Fatal(got)
	}
	if got := observe(ObserveCommand{AgentStart: agent(registry.AgentRunning)}).Agent.Phase; got != registry.AgentRunning {
		t.Fatal(got)
	}
	if got := observe(ObserveCommand{Agent: agent(registry.AgentCancelled)}).Agent.Phase; got != registry.AgentCancelled {
		t.Fatal(got)
	}
	summary := registry.ContextSummary{Presence: registry.Reported, Epoch: 1, Phase: registry.ContextActive}
	if got := observe(ObserveCommand{Context: &summary}).Context; got != summary {
		t.Fatal(got)
	}
	url := "https://chatgpt.com/c/1"
	if got := observe(ObserveCommand{Conversation: &url}).ConversationURL; got != url {
		t.Fatal(got)
	}
	none := ""
	if got := observe(ObserveCommand{Conversation: &none}).ConversationURL; got != "" {
		t.Fatal(got)
	}
	relative := "chatgpt.com/c/1"
	turn := w.turnOf("t")
	for _, cmd := range []ObserveCommand{{ID: "t", TurnID: turn}, {ID: "t", TurnID: turn, Opened: &loaded, Activity: &idle}, {ID: "t", TurnID: turn, Conversation: &relative}} {
		_, err := w.s.Observe(background, cmd)
		refused(t, err, registry.ErrValue)
	}
}

func TestAnAgentStartHoldsTheLeaseAndOtherFactsDoNot(t *testing.T) {
	w := opened(t)
	w.thread("t")
	held := map[bool]int{}
	w.disk.during = func() { held[w.lease.holding()]++ }
	must[*ObserveResult](t)(w.s.Observe(background, ObserveCommand{ID: "t", TurnID: w.turnOf("t"), AgentStart: agent(registry.AgentRunning)}))
	if held[true] != 1 || held[false] != 0 {
		t.Fatal(held)
	}
	must[*ObserveResult](t)(w.s.Observe(background, ObserveCommand{ID: "t", TurnID: w.turnOf("t"), Agent: agent(registry.AgentFailed)}))
	if held[true] != 1 || held[false] != 1 {
		t.Fatal(held)
	}
}
