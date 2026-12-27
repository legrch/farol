package binding

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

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
