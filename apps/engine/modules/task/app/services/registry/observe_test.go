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
	id := w.admit()
	observe := func(cmd ObserveCommand) Task {
		t.Helper()
		cmd.ID, cmd.TurnID = id, w.turnOf(id)
		return *must[*ObserveResult](t)(w.s.Observe(background, cmd)).Task
	}
	failed, loaded := false, true
	idle, running := registry.ActivityIdle, registry.ActivityRunning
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
	if got := observe(ObserveCommand{Agent: agent(registry.AgentRunning)}).Agent.Phase; got != registry.AgentRunning {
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
	turn := w.turnOf(id)
	for _, cmd := range []ObserveCommand{{ID: id, TurnID: turn}, {ID: id, TurnID: turn, Opened: &loaded, Activity: &idle}, {ID: id, TurnID: turn, Conversation: &relative}} {
		_, err := w.s.Observe(background, cmd)
		refused(t, err, registry.ErrValue)
	}
}

func TestAFactAboutAnAgentTakesNoLease(t *testing.T) {
	w := opened(t)
	id := w.admit()
	held := map[bool]int{}
	w.disk.during = func() { held[w.lease.holding()]++ }
	must[*ObserveResult](t)(w.s.Observe(background, ObserveCommand{ID: id, TurnID: w.turnOf(id), Agent: agent(registry.AgentUnknown)}))
	if held[true] != 0 || held[false] != 1 {
		t.Fatal(held)
	}
}
