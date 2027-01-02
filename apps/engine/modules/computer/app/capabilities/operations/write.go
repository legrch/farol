package operations

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// rowBound is how long an owner in this engine waits for one of its rows: the
// tunnel is started and stopped whatever the disk does.
const rowBound = 500 * time.Millisecond

// Write appends one row of the engine's own. It is written whatever became of
// ctx. The rows are written in their order, and the caller waits for each only
// shortly, whatever the disk does.
func (c *Capability) Write(ctx context.Context, own audit.Own) {
	row := audit.Item{Event: fields.Marshal(own.Event(c.Now()))}
	ctx, cancel := within(context.WithoutCancel(ctx), c.Timers, rowBound)
	defer cancel()
	select {
	case c.turn <- struct{}{}:
		c.record(ctx, row, func() { <-c.turn })
	case <-ctx.Done():
		c.calls.lose(row)
	}
}

// record writes one row of the engine's own, for a caller that waits until ctx
// ends and goes on whatever became of it. The work goes on past that, and ended
// says when it is over. A row that has no turn is lost and counted; none is
// written twice. A closed log still takes it.
func (c *Capability) record(ctx context.Context, row audit.Item, ended func()) {
	_, err := begin(ctx, context.WithoutCancel(ctx), c.calls, true, func(ctx context.Context, _ func() bool) (*struct{}, error) {
		defer ended()
		_, err := c.Log.Append(ctx, capabilityport.AppendParams{
			Writer:   "",
			Items:    []audit.Item{row},
			Counters: nil,
			GivenUp:  nil,
		})
		return nil, err
	})
	if errors.Is(err, errBusy) {
		ended()
		c.calls.lose(row)
	}
}

// lose counts a row that is not written.
func (c *calls) lose(row audit.Item) {
	event, _ := audit.Observed(row.Event, row.Workspace, nil, "")
	counted := audit.Counters{DroppedEntries: 1}
	if event.Uncertain {
		counted.UnrecordedUncertainEntries = 1
	}
	c.gate.Lock()
	defer c.gate.Unlock()
	c.lost.Add(counted)
}
