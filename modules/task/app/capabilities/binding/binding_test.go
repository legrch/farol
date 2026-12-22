package binding

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/task/app/port"
	"github.com/legrch/farol/modules/task/domain/task"
)

type pinnedAuthority struct {
	binding  task.Binding
	err      error
	rechecks int
	parent   task.Parent
}

func (a *pinnedAuthority) Resolve(context.Context, port.Selection) (task.Binding, error) {
	return a.binding, a.err
}
func (a *pinnedAuthority) Recheck(context.Context, task.Binding) error { a.rechecks++; return a.err }
func (a *pinnedAuthority) RecheckParent(_ context.Context, p task.Parent) error {
	a.parent = p
	return a.err
}

func TestPinHoldsTheSelectedBinding(t *testing.T) {
	ctx := context.Background()
	selected := task.Binding{Provider: task.Codex, Model: "selected-model"}
	other := selected
	other.Model = "other-model"
	delegate := &pinnedAuthority{binding: selected}
	a := Pin(selected, delegate)
	if got, err := a.Resolve(ctx, port.Selection{}); err != nil || got != selected {
		t.Fatal(got, err)
	}
	delegate.binding = other
	if got, err := a.Resolve(ctx, port.Selection{}); !errors.Is(err, task.ErrIdentity) || got != (task.Binding{}) {
		t.Fatal("changed resolver substituted a model", got, err)
	}
	if err := a.Recheck(ctx, other); !errors.Is(err, task.ErrIdentity) || delegate.rechecks != 0 {
		t.Fatal("foreign binding reached the delegate", err)
	}
	if err := a.Recheck(ctx, selected); err != nil || delegate.rechecks != 1 {
		t.Fatal(err)
	}
	parent := task.Parent{ThreadID: "parent", TurnID: "turn"}
	if err := a.RecheckParent(ctx, parent); err != nil || delegate.parent != parent {
		t.Fatal(err)
	}
	delegate.err = task.ErrUnknown
	if got, err := a.Resolve(ctx, port.Selection{}); !errors.Is(err, task.ErrUnknown) || got != (task.Binding{}) {
		t.Fatal("delegate failure replaced", got, err)
	}
	if err := a.Recheck(ctx, selected); !errors.Is(err, task.ErrUnknown) {
		t.Fatal(err)
	}
	if err := a.RecheckParent(ctx, parent); !errors.Is(err, task.ErrUnknown) {
		t.Fatal(err)
	}
}
