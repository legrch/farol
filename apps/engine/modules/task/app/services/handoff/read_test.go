package handoff

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestATaskOfAChatIsNotShown(t *testing.T) {
	e := start(t)
	granted := e.grant
	binding, admission := granted.Selection.Binding(), task.AdmissionBinding{OwnerID: "owner"}
	if !e.visible(&granted, binding, task.Parent{}, admission) {
		t.Fatal("the grant hides its own task")
	}
	if e.visible(&granted, binding, task.Parent{ThreadID: "chat", TurnID: "turn"}, admission) {
		t.Fatal("a Chat task is shown")
	}
	if e.visible(&granted, binding, task.Parent{}, task.AdmissionBinding{}) {
		t.Fatal("a task of no owner is shown")
	}
}
