package continuity

import (
	"context"
	"reflect"
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestRestoreTellsWhatAStartFound(t *testing.T) {
	d := serve(t)
	d.open()
	var asked app.RestoreCommand
	answer := app.RestoreResult{
		Views: []app.TaskView{{TaskID: "task", View: app.View{Epoch: 2, Phase: session.Active, Source: session.CanonicalHistory}}},
		Swept: []string{"old"}, Fence: app.RecoverResult{Status: app.FenceReconciled, Unresolved: 3},
	}
	d.owner.restore = func(_ context.Context, cmd app.RestoreCommand) (*app.RestoreResult, error) {
		asked = cmd
		return &answer, nil
	}
	body := wire.ChatSessionRestore{Tasks: []wire.ChatSessionTask{{Task: "task"}}, Loaded: true, Model: "model"}
	source := "canonical_history"
	want := wire.ChatSessionRestored{Status: "reconciled", Unresolved: 3,
		Views: []wire.ChatSessionView{{Task: "task", Epoch: "2", Phase: "active", Source: &source}},
		Swept: []wire.ChatSessionTask{{Task: "old"}}}
	if got := d.result("chat.session.restore", body); got.Restored == nil || !reflect.DeepEqual(*got.Restored, want) {
		t.Fatalf("%+v", got.Restored)
	}
	if !asked.Loaded || asked.ModelID != "model" || !reflect.DeepEqual(asked.Tasks, []string{"task"}) {
		t.Fatalf("%+v", asked)
	}

	// The list of what was removed only tells: one too long for a frame is cut.
	answer = app.RestoreResult{Fence: app.RecoverResult{Status: app.FenceKept, Code: "CONTEXT_STORE_UNREADABLE", Held: true}}
	for i := range 1025 {
		answer.Swept = append(answer.Swept, strconv.Itoa(i))
	}
	got := d.result("chat.session.restore", body).Restored
	if got == nil || got.Status != "kept" || got.Code == nil || *got.Code != "CONTEXT_STORE_UNREADABLE" || !got.Held || len(got.Views) != 0 || len(got.Swept) != 1024 {
		t.Fatalf("%+v", got)
	}
}

func TestDeleteSaysWhetherTheContextIsGone(t *testing.T) {
	d := serve(t)
	d.open()
	for status, err := range map[string]error{
		"done":    nil,
		"refused": failure.New(failure.Refused, "CONTEXT_PUBLICATION_TASK_RETAINED"),
		"unknown": failure.New(failure.Unknown, "X"),
	} {
		d.owner.remove = err
		if got := d.result("chat.session.delete", gone); got.Deleted == nil || got.Deleted.Status != status {
			t.Fatal(status, got.Deleted)
		}
	}
	if want := (app.DeleteCommand{TaskID: "task", ModelID: "model"}); len(d.owner.deleted) != 3 || d.owner.deleted[0] != want {
		t.Fatal(d.owner.deleted)
	}
}
