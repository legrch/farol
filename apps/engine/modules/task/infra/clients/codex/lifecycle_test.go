package codex

import (
	"context"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// The lifecycle of a completed turn is read without one of its items.
func TestSourceOnlyLifecycleReadsNoItem(t *testing.T) {
	c, f := newFixture(t)
	lifecycle, err := c.Lifecycle(context.Background(), clientport.LifecycleParams{
		Binding: c.selection.Binding,
		Turn:    completeRef(),
	})
	if err != nil || lifecycle != task.Completed || len(f.seen("thread/items/list")) != 0 || len(f.seen("thread/read")) != 2 {
		t.Fatal(lifecycle, err, len(f.seen("thread/items/list")), len(f.seen("thread/read")))
	}
}
