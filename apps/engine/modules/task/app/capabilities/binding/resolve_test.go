package binding

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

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
