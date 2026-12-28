package handoff

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func deadlines() *budget.Capability { return budget.New(time.Now, context.WithDeadline) }

// occupied is a lifetime another call never leaves.
type occupied struct {
	capability.HandoffLifetime
	entered chan struct{}
}

func (o occupied) Hold(ctx context.Context) (func(), error) {
	close(o.entered)
	<-ctx.Done()
	return nil, task.ErrUnavailable
}

func TestAWaitForATurnEndsWithTheExecutionAndLeavesItsCall(t *testing.T) {
	over, waited, inside := make(chan struct{}), make(chan error, 1), make(chan struct{})
	ctx := budget.Ending(t.Context(), over)
	go func() {
		_, err := patient{occupied{entered: inside}, deadlines()}.Hold(ctx)
		waited <- err
	}()
	<-inside
	select {
	case err := <-waited:
		t.Fatal("the wait ended by itself", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(over)
	select {
	case err := <-waited:
		if err != task.ErrUnavailable || ctx.Err() != nil {
			t.Fatal(err, ctx.Err())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the wait outlived the Stop")
	}
}
