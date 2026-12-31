package codex

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// The lifecycle of a completed turn is read without one of its items.
func TestSourceOnlyLifecycleReadsNoItem(t *testing.T) {
	c, f := newFixture(t)
	lifecycle, err := c.Lifecycle(context.Background(), c.selection.Binding, completeRef())
	if err != nil || lifecycle != task.Completed || len(f.seen("thread/items/list")) != 0 || len(f.seen("thread/read")) != 2 {
		t.Fatal(lifecycle, err, len(f.seen("thread/items/list")), len(f.seen("thread/read")))
	}
}
