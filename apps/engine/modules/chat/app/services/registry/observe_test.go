package registry

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

func TestObserveTakesOneFactAtATime(t *testing.T) {
	w := opened(t)
	id := w.admit()
	observe := func(cmd ObserveTaskCommand) Task {
		t.Helper()
		cmd.ID, cmd.TurnID = id, w.turnOf(id)
		return *must[*ObserveTaskResult](t)(w.s.ObserveTask(background, cmd)).Task
	}
	failed, loaded := false, true
	idle, running := conversation.ActivityIdle, conversation.ActivityRunning
	if got := observe(ObserveTaskCommand{Opened: &failed}).Lifecycle; got != conversation.Failed {
		t.Fatal(got)
	}
	if got := observe(ObserveTaskCommand{Opened: &loaded}).Lifecycle; got != conversation.Idle {
		t.Fatal(got)
	}
	if got := observe(ObserveTaskCommand{Activity: &running}).Lifecycle; got != conversation.Running {
		t.Fatal(got)
	}
	if got := observe(ObserveTaskCommand{Activity: &idle}).Lifecycle; got != conversation.TabCompleted {
		t.Fatal(got)
	}
	summary := conversation.ContextSummary{
		Presence: conversation.Reported,
		Epoch:    1,
		Phase:    session.Active,
	}
	if got := observe(ObserveTaskCommand{Context: &summary}).Context; got != summary {
		t.Fatal(got)
	}
	url := "https://chatgpt.com/c/1"
	if got := observe(ObserveTaskCommand{Conversation: &url}).ConversationURL; got != url {
		t.Fatal(got)
	}
	none := ""
	if got := observe(ObserveTaskCommand{Conversation: &none}).ConversationURL; got != "" {
		t.Fatal(got)
	}
	relative := "chatgpt.com/c/1"
	turn := w.turnOf(id)
	for _, cmd := range []ObserveTaskCommand{{
		ID:     id,
		TurnID: turn,
	}, {
		ID:       id,
		TurnID:   turn,
		Opened:   &loaded,
		Activity: &idle,
	}, {
		ID:           id,
		TurnID:       turn,
		Conversation: &relative,
	}} {
		_, err := w.s.ObserveTask(background, cmd)
		refused(t, err, domain.ErrConversationValue)
	}
}

func TestAFactTakesNoLease(t *testing.T) {
	w := opened(t)
	id := w.admit()
	held := map[bool]int{}
	w.disk.during = func() { held[w.lease.holding()]++ }
	summary := conversation.ContextSummary{
		Presence: conversation.Reported,
		Epoch:    1,
		Phase:    session.Active,
	}
	must[*ObserveTaskResult](t)(w.s.ObserveTask(background, ObserveTaskCommand{
		ID:      id,
		TurnID:  w.turnOf(id),
		Context: &summary,
	}))
	if held[true] != 0 || held[false] != 1 {
		t.Fatal(held)
	}
}
