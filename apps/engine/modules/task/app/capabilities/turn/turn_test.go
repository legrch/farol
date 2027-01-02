package turn

import (
	"context"
	"strconv"
	"testing"
	"time"

	budgetcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	systemclock "github.com/legrch/farol/pkg/clock"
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

func (c *readingClient) Observe(ctx context.Context, _ clientport.ObserveParams) (clientport.Observation, error) {
	c.read(ctx)
	return clientport.Observation{}, nil
}

func (c *readingClient) Lifecycle(ctx context.Context, _ clientport.LifecycleParams) (task.Lifecycle, error) {
	c.read(ctx)
	return task.Running, nil
}

func (c *readingClient) FindNewTurn(ctx context.Context, _ clientport.FindNewTurnParams) (*string, error) {
	c.read(ctx)
	return nil, nil
}

func (c *readingClient) FindSteering(ctx context.Context, _ clientport.FindSteeringParams) (*string, error) {
	c.read(ctx)
	return nil, nil
}

func TestTheReadsOfATurnLeaveTheCallTimeToAnswer(t *testing.T) {
	_, j, a, _ := setup(task.Codex)
	_, route := ownerRoute(t, j)
	codex := &readingClient{}
	built, err := shared().Build(capabilityport.BuildParams{
		Route:     route,
		Over:      codex,
		Authority: a,
		Effects:   false,
	})
	if err != nil {
		t.Fatal(err)
	}
	end := time.Now().Add(20 * time.Second)
	budgeted, err := budgetcap.New(time.Now, systemclock.System{}).Effect(context.Background(), strconv.FormatInt(end.UnixMilli(), 10))
	if err != nil {
		t.Fatal(err)
	}
	call, cancel := budgeted.Context, budgeted.Cancel
	defer cancel()
	at, known := a.binding, reference(task.Codex, "turn-1")
	_, _ = built.Observe(call, clientport.ObserveParams{
		Binding: at,
		At:      known,
	})
	_, _ = built.Lifecycle(call, clientport.LifecycleParams{
		Binding: at,
		Turn:    known,
	})
	_, _ = built.FindNewTurn(call, clientport.FindNewTurnParams{
		Binding:   at,
		Known:     known,
		MessageID: "message",
	})

	_, _ = built.FindSteering(call, clientport.FindSteeringParams{
		Binding:   at,
		Turn:      known,
		MessageID: "message",
	})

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
