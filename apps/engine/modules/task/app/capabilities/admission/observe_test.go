package admission

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
)

func TestFilesystemLogicConcreteOwnerComposition(t *testing.T) {
	_, m := filesystemFixture(t)
	o, _ := New(m, "task", &taskrepo.Standing{})
	r, _ := o.Select(task.CurrentBinding{
		OwnerID:       "owner",
		SessionID:     "authority-session",
		TaskID:        "task",
		TaskEpoch:     1,
		ParticipantID: "participant",
		TurnID:        "farol-turn",
	})
	binding := filesystemBinding(task.Codex)
	s := turnOver(t, r, filesystemAuthority{binding}, filesystemProvider{filesystemReference(task.Codex, "create")})
	if _, err := s.Apply(filesystemCtx, createEffect("bounded fixture")); err != nil {
		t.Fatal(err)
	}
	var active bool
	if err := r.WithCurrent(filesystemCtx, func(b *task.CurrentBinding) error { active = b != nil; return nil }); err != nil || !active {
		t.Fatal("selected owner did not publish")
	}
	result, err := observed(filesystemCtx, r, filesystemProvider{filesystemReference(task.Codex, "create")}, "task")
	if err != nil || !result.Lifecycle().Terminal() || result.Result() != "final" {
		t.Fatalf("result: %+v %v", result, err)
	}
	if err := r.WithCurrent(filesystemCtx, func(b *task.CurrentBinding) error { active = b != nil; return nil }); err != nil || active {
		t.Fatal("terminal result did not close owner")
	}
}
