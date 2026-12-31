package audit

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// rowBound is how long an owner in this engine waits for one of its rows: the
// tunnel is started and stopped whatever the disk does.
const rowBound = 500 * time.Millisecond

// rows writes the rows of one owner in this engine, in their order. The owner waits
// for each only shortly, whatever the disk does.
type rows struct {
	log *Lifetime
	now func() time.Time
	// turn is filled while a row is being written.
	turn chan struct{}
}

func newRows(log *Lifetime, now func() time.Time) rows {
	return rows{log: log, now: now, turn: make(chan struct{}, 1)}
}

// write appends one row. It is written whatever became of ctx.
func (r rows) write(ctx context.Context, own audit.Own) {
	row := audit.Item{Event: audit.Marshal(own.Event(r.now()))}
	ctx, cancel := within(context.WithoutCancel(ctx), r.log.Timers, rowBound)
	defer cancel()
	select {
	case r.turn <- struct{}{}:
		r.log.record(ctx, row, func() { <-r.turn })
	case <-ctx.Done():
		r.log.calls.lose(row)
	}
}
