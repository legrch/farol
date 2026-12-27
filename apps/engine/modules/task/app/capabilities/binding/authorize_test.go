package binding

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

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
