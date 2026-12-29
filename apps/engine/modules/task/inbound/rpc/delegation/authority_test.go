package delegation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type pinnedAuthority struct {
	binding  task.Binding
	err      error
	rechecks int
	parent   task.Parent
}

func (a *pinnedAuthority) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return a.binding, a.err
}

func (a *pinnedAuthority) Recheck(context.Context, task.Binding) error { a.rechecks++; return a.err }

func (a *pinnedAuthority) RecheckParent(_ context.Context, p task.Parent) error {
	a.parent = p
	return a.err
}

var (
	selected = task.Binding{Provider: task.Codex, Model: "selected-model"}
	other    = task.Binding{Provider: task.Codex, Model: "other-model"}
)

// pinned is a route on its selected binding over a delegate that agrees.
func pinned() (context.Context, *pinnedAuthority, *boundAuthority) {
	delegate := &pinnedAuthority{binding: selected}
	return context.Background(), delegate, bindAuthority(selected, delegate)
}

func TestResolveHoldsTheSelectedBinding(t *testing.T) {
	ctx, delegate, c := pinned()
	if got, err := c.Resolve(ctx, task.Selection{}); err != nil || got != selected {
		t.Fatal(got, err)
	}
	delegate.binding = other
	if got, err := c.Resolve(ctx, task.Selection{}); !errors.Is(err, task.ErrIdentity) || got != (task.Binding{}) {
		t.Fatal("changed resolver substituted a model", got, err)
	}
	delegate.err = task.ErrUnknown
	if got, err := c.Resolve(ctx, task.Selection{}); !errors.Is(err, task.ErrUnknown) || got != (task.Binding{}) {
		t.Fatal("delegate failure replaced", got, err)
	}
}

func TestRecheckAdmitsOnlyTheSelectedBinding(t *testing.T) {
	ctx, delegate, c := pinned()
	if err := c.Recheck(ctx, other); !errors.Is(err, task.ErrIdentity) || delegate.rechecks != 0 {
		t.Fatal("foreign binding reached the delegate", err)
	}
	if err := c.Recheck(ctx, selected); err != nil || delegate.rechecks != 1 {
		t.Fatal(err)
	}
	delegate.err = task.ErrUnknown
	if err := c.Recheck(ctx, selected); !errors.Is(err, task.ErrUnknown) {
		t.Fatal(err)
	}
}

func TestTheParentIsRecheckedByTheDelegate(t *testing.T) {
	ctx, delegate, c := pinned()
	parent := task.Parent{ThreadID: "parent", TurnID: "turn"}
	if err := c.RecheckParent(ctx, parent); err != nil || delegate.parent != parent {
		t.Fatal(err)
	}
	delegate.err = task.ErrUnknown
	if err := c.RecheckParent(ctx, parent); !errors.Is(err, task.ErrUnknown) {
		t.Fatal(err)
	}
}
