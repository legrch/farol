package turn

import (
	"context"
	"strconv"
	"testing"
	"time"

	budgetcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// readingClient keeps the deadline of each read of Codex.
type readingClient struct {
	clientport.ProfileClient
	reads []time.Time
}

func (c *readingClient) read(ctx context.Context) {
	end, _ := ctx.Deadline()
	c.reads = append(c.reads, end)
}

func (c *readingClient) Observe(ctx context.Context, _ task.Binding, _ task.Reference) (clientport.Observation, error) {
	c.read(ctx)
	return clientport.Observation{}, nil
}

func (c *readingClient) Lifecycle(ctx context.Context, _ task.Binding, _ task.Reference) (task.Lifecycle, error) {
	c.read(ctx)
	return task.Running, nil
}

func (c *readingClient) NewTurn(ctx context.Context, _ task.Binding, _ task.Reference, _ string) (string, bool, error) {
	c.read(ctx)
	return "", false, nil
}

func (c *readingClient) Steered(ctx context.Context, _ task.Binding, _ task.Reference, _ string) (bool, error) {
	c.read(ctx)
	return false, nil
}

func TestTheReadsOfATurnLeaveTheCallTimeToAnswer(t *testing.T) {
	_, j, a, _ := setup(task.Codex)
	_, route := ownerRoute(t, j)
	codex := &readingClient{}
	built, err := shared().Build(route, codex, a, false)
	if err != nil {
		t.Fatal(err)
	}
	end := time.Now().Add(20 * time.Second)
	call, cancel, err := budgetcap.New(time.Now, context.WithDeadline).Effect(context.Background(), strconv.FormatInt(end.UnixMilli(), 10))
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	at, known := a.binding, reference(task.Codex, "turn-1")
	_, _ = built.Observe(call, at, known)
	_, _ = built.Lifecycle(call, at, known)
	_, _, _ = built.NewTurn(call, at, known, "message")
	_, _ = built.Steered(call, at, known, "message")
	total, _ := call.Deadline()
	if len(codex.reads) != 4 {
		t.Fatal(codex.reads)
	}
	for _, read := range codex.reads {
		if read.IsZero() || !read.Before(total) {
			t.Fatal("a read may use the whole of the call", read, total)
		}
	}
}
