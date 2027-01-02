package log

import (
	"context"
	"strings"
	"testing"
	"time"

	systemclock "github.com/legrch/farol/pkg/clock"
)

// A flush gives up at its end and leaves the batch under way alone.
func TestAFlushIsBounded(t *testing.T) {
	o := newOwner()
	hold := make(chan struct{})
	o.scripted[methodAppend] = []reply{{status: "ok", data: `{"entries":["kept"],"saved":true}`, hold: hold}}
	j, _, _ := opened(t, o)
	ends, end := context.WithCancel(context.Background())
	j.deps.Deadlines = storeTimeout(func(context.Context, time.Duration) (context.Context, context.CancelFunc) { return ends, end })
	j.record(numbered(1), true)
	o.arrive(t, methodAppend)
	end()
	if flushed := j.Flush(context.Background(), time.Minute); flushed.OK {
		t.Error("stored")
	}
	close(hold)
	j.deps.Deadlines = systemclock.System{}
	if flushed := j.Flush(context.Background(), time.Minute); !flushed.OK || len(o.bodies(methodAppend)) != 1 || !strings.Contains(string(flushed.Diagnostics), `"droppedEntries":0`) {
		t.Errorf("%s", flushed.Diagnostics)
	}
}

type storeTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)

func (f storeTimeout) WithTimeout(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	return f(ctx, limit)
}

func (storeTimeout) WithDeadline(ctx context.Context, end time.Time) (context.Context, context.CancelFunc) {
	return context.WithDeadline(ctx, end)
}
