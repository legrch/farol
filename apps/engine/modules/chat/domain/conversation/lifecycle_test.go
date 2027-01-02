package conversation

import (
	"fmt"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// owned is the task the owner's admission makes of candidate i.
func owned(i int) Tab {
	return Tab{
		ID:             fmt.Sprintf("task-%d", i),
		SessionID:      fmt.Sprintf("session-%d", i),
		TurnID:         fmt.Sprintf("turn-%d", i),
		Label:          fmt.Sprintf("ChatGPT task %d", i),
		RequestedModel: "Account default",
		RequestedMode:  "Account default",
		Lifecycle:      Idle,
	}
}

func summary(phase AgentPhase, delivery Delivery) AgentSummary {
	return AgentSummary{
		Presence:    Reported,
		Binding:     strings.Repeat("a", 64),
		Phase:       phase,
		WorkspaceID: "workspace-a",
		Delivery:    delivery,
		Enforcement: EnforcementVerified,
	}
}

var lifecycles = []Lifecycle{Idle, Running, Cancelled, TabCompleted, Failed, Unknown}

func TestNormalizedRefusesAValueOutsideItsRule(t *testing.T) {
	agent := func(edit func(*AgentSummary)) func(*Tab) {
		return func(task *Tab) {
			task.Agent = summary(AgentRunning, DeliveryNone)
			edit(&task.Agent)
		}
	}
	context := func(edit func(*ContextSummary)) func(*Tab) {
		return func(task *Tab) {
			task.Context = ContextSummary{
				Presence: Reported,
				Epoch:    1,
				Phase:    session.Active,
			}
			edit(&task.Context)
		}
	}
	long := strings.Repeat("x", 161)
	for name, edit := range map[string]func(*Tab){
		"lifecycle":           func(task *Tab) { task.Lifecycle = "event_driven" },
		"no lifecycle":        func(task *Tab) { task.Lifecycle = "" },
		"label":               func(task *Tab) { task.Label = long[:81] },
		"model":               func(task *Tab) { task.RequestedModel = long[:121] },
		"mode":                func(task *Tab) { task.ObservedMode = " " },
		"url":                 func(task *Tab) { task.ConversationURL = "chatgpt.com" },
		"agent presence":      func(task *Tab) { task.Agent.Presence = 3 },
		"absent agent fields": func(task *Tab) { task.Agent.WorkspaceID = "w" },
		"agent phase":         agent(func(a *AgentSummary) { a.Phase = "idle" }),
		"agent workspace":     agent(func(a *AgentSummary) { a.WorkspaceID = long[:121] }),
		"agent delivery":      agent(func(a *AgentSummary) { a.Delivery = "" }),
		"agent enforcement":   agent(func(a *AgentSummary) { a.Enforcement = "" }),
		"agent observation":   agent(func(a *AgentSummary) { a.Observation = "stale" }),
		"agent binding":       agent(func(a *AgentSummary) { a.Binding = strings.Repeat("g", 64) }),
		"context presence":    func(task *Tab) { task.Context.Presence = 3 },
		"absent context":      func(task *Tab) { task.Context.Epoch = 1 },
		"context epoch":       context(func(c *ContextSummary) { c.Epoch = maxInteger + 1 }),
		"context phase":       context(func(c *ContextSummary) { c.Phase = "" }),
		"context source":      context(func(c *ContextSummary) { c.Source = "other" }),
		"context code":        context(func(c *ContextSummary) { c.Code = long }),
	} {
		task := owned(1)
		edit(&task)
		if _, err := task.normalized(); err != domain.ErrConversationValue {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestNormalizedKeepsEveryLegalWord(t *testing.T) {
	task := owned(1)
	task.RequestedModel, task.ObservedModel, task.RequestedMode, task.ObservedMode = " a ", " b ", " c ", " d "
	for _, lifecycle := range lifecycles {
		task.Lifecycle = lifecycle
		for _, phase := range []AgentPhase{AgentRunning, AgentCompleted, AgentCancelled, AgentFailed, AgentUnknown} {
			task.Agent = summary(phase, DeliveryAcknowledged)
			task.Agent.Binding, task.Agent.Observation = "", ObservationUnavailable
			if got, err := task.normalized(); err != nil || got.Agent != task.Agent {
				t.Fatal(lifecycle, phase, err)
			}
		}
	}
	for _, phase := range []session.Phase{
		session.Active, session.Quiescing, session.CheckpointRequested, session.Validated, session.DurablyStored,
		session.HandoffOffered, session.HostContextConfirmed, session.OldEpochRetired, session.Blocked, session.OutcomeUnknown,
	} {
		task.Context = ContextSummary{
			Presence: Reported,
			Epoch:    maxInteger,
			Phase:    phase,
			Source:   session.RetainedAgent,
			Code:     " kept ",
		}
		got, err := task.normalized()
		if err != nil || got.Context != task.Context {
			t.Fatal(phase, err)
		}
		if got.RequestedModel != "a" || got.ObservedModel != "b" || got.RequestedMode != "c" || got.ObservedMode != "d" {
			t.Fatalf("%+v", got)
		}
	}
}

// Half a surrogate pair is storable and not portable in an identity; a label may
// keep it, as it is only shown.
func TestOnlyIdentitiesAndTheAddressHaveToBePortable(t *testing.T) {
	const half = "a\xed\xa0\x80"
	whole := owned(1)
	whole.Label = half
	whole.Agent = summary(AgentRunning, DeliveryNone)
	if _, err := whole.normalized(); err != nil || !whole.Portable() {
		t.Fatal(err)
	}
	for name, spoil := range map[string]func(*Tab){
		"task":      func(t *Tab) { t.ID = half },
		"session":   func(t *Tab) { t.SessionID = half },
		"turn":      func(t *Tab) { t.TurnID = half },
		"workspace": func(t *Tab) { t.Agent.WorkspaceID = half },
		"address":   func(t *Tab) { t.ConversationURL = "https://chatgpt.com/c/" + half },
	} {
		task := whole
		spoil(&task)
		if _, err := task.normalized(); err != nil || task.Portable() {
			t.Error(name, err)
		}
	}
}
