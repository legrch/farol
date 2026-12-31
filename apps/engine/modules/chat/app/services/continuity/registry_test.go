package continuity

import (
	"context"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

func TestTabsShowRecoveredContextsAndForgetClosedOnes(t *testing.T) {
	store := &restorer{answer: RestoreResult{Views: []TaskView{
		{TaskID: "task", View: session.View{Epoch: 2, Phase: session.Blocked, Source: session.RetainedAgent, Code: "D"}},
		{TaskID: "odd", View: session.View{Epoch: -1, Phase: session.Active}},
	}}}
	recovery := New(HoldFences(&fences{standing: true}), store)
	tabs := Registry{Service: recovery}
	got, err := tabs.Recover(context.Background(), []string{"task", "odd"}, true)
	want := map[string]conversation.ContextSummary{
		"task": {Presence: conversation.Reported, Epoch: 2, Phase: conversation.ContextBlocked, Source: conversation.SourceAgent, Code: "D"},
		"odd":  {Presence: conversation.Reported, Phase: conversation.ContextActive},
	}
	if err != nil || !got.Restored || !reflect.DeepEqual(got.Shown, want) || len(store.restored) != 1 || !store.restored[0].Loaded || !reflect.DeepEqual(store.restored[0].Tasks, []string{"task", "odd"}) {
		t.Fatal(got, store.restored, err)
	}
	if err := tabs.Delete(context.Background(), "task"); err != nil || len(store.deleted) != 1 || store.deleted[0].TaskID != "task" {
		t.Fatal(store.deleted, err)
	}
}
