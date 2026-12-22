package delegation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/task/app/port"
	"github.com/legrch/farol/modules/task/domain/task"
)

func TestAdmitAllowsOnlyTheSelectedAdmission(t *testing.T) {
	selected := port.CurrentBinding{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 2, ParticipantID: "participant", TurnID: "turn"}
	s := New(selected)
	other := []func(*port.CurrentBinding){
		func(b *port.CurrentBinding) { b.OwnerID = "other" },
		func(b *port.CurrentBinding) { b.SessionID = "other" },
		func(b *port.CurrentBinding) { b.TaskID = "other" },
		func(b *port.CurrentBinding) { b.TaskEpoch++ },
		func(b *port.CurrentBinding) { b.ParticipantID = "other" },
		func(b *port.CurrentBinding) { b.TurnID = "other" },
	}
	for _, active := range []bool{false, true} {
		current := selected
		if out, err := s.Admit(context.Background(), AdmitQuery{Current: &current, Active: active}); err != nil || out == nil {
			t.Fatal("selected admission refused", active, err)
		}
		for n, change := range other {
			current = selected
			change(&current)
			if out, err := s.Admit(context.Background(), AdmitQuery{Current: &current, Active: active}); out != nil || !errors.Is(err, task.ErrIdentity) {
				t.Fatal("another admission accepted", n, active, err)
			}
		}
	}
	if out, err := s.Admit(context.Background(), AdmitQuery{}); err != nil || out == nil {
		t.Fatal("absent admission refused an inactive call", err)
	}
	if out, err := s.Admit(context.Background(), AdmitQuery{Active: true}); out != nil || !errors.Is(err, task.ErrState) {
		t.Fatal("absent admission accepted as active", err)
	}
}
