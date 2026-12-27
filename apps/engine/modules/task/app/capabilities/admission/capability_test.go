package admission

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type owner struct {
	current *task.CurrentBinding
	err     error
	calls   int // callback invocations
	repeat  bool
}

func (o *owner) WithCurrent(_ context.Context, f func(*task.CurrentBinding) error) error {
	err := f(o.current)
	if o.repeat {
		_ = f(o.current)
	}
	if o.err != nil {
		return o.err
	}
	return err
}

func selected() task.CurrentBinding {
	return task.CurrentBinding{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn"}
}

func TestNewRefusesMissingOwnerAndInvalidSelection(t *testing.T) {
	if _, err := New(nil, selected()); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal(err)
	}
	bad := selected()
	bad.TaskEpoch = 0
	if _, err := New(&owner{}, bad); !errors.Is(err, task.ErrInvalid) {
		t.Fatal(err)
	}
	if c, err := New(&owner{}, selected()); err != nil || c == nil {
		t.Fatal(c, err)
	}
}
