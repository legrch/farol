package journal

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestAFlushSaysWhetherAllIsStored(t *testing.T) {
	for name, test := range map[string]struct {
		append, flush []reply
		want          bool
	}{
		"stored":          {nil, nil, true},
		"not saved":       {nil, []reply{{status: "ok", data: `{"saved":false,"drained":true}`}}, false},
		"not drained":     {nil, []reply{{status: "ok", data: `{"saved":true,"drained":false}`}}, false},
		"refused":         {nil, []reply{{status: "refused"}}, false},
		"lost":            {nil, []reply{{err: failure.New(failure.Unknown, "lost")}}, false},
		"a record lost":   {[]reply{{status: "refused"}}, nil, false},
		"a record unkept": {[]reply{{status: "ok", data: `{"entries":["unknown"],"saved":true}`}}, nil, false},
	} {
		o := newOwner()
		o.scripted[methodAppend], o.scripted[methodFlush] = test.append, test.flush
		j, _, _ := opened(t, o)
		// The pump is kept out, so that the flush itself sends the record.
		j.pumping = true
		j.record(numbered(1), true)
		if _, _, got := j.Flush(context.Background(), time.Minute); got != test.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestAFlushAsksAgainUntilItIsTaken(t *testing.T) {
	o := newOwner()
	o.scripted[methodFlush] = []reply{{status: "unavailable", code: "capability_unavailable"}}
	j, timers, _ := opened(t, o)
	stored := make(chan bool, 1)
	go func() { _, _, got := j.Flush(context.Background(), time.Minute); stored <- got }()
	fire(t, timers, flushAgain)
	if !<-stored || len(o.bodies(methodFlush)) != 2 {
		t.Error(len(o.bodies(methodFlush)))
	}
}

// A flush gives up at its end and leaves the batch under way alone.
func TestAFlushIsBounded(t *testing.T) {
	o := newOwner()
	hold := make(chan struct{})
	o.scripted[methodAppend] = []reply{{status: "ok", data: `{"entries":["kept"],"saved":true}`, hold: hold}}
	j, _, _ := opened(t, o)
	ends, end := context.WithCancel(context.Background())
	j.deps.WithTimeout = func(context.Context, time.Duration) (context.Context, context.CancelFunc) { return ends, end }
	j.record(numbered(1), true)
	o.arrive(t, methodAppend)
	end()
	if _, _, stored := j.Flush(context.Background(), time.Minute); stored {
		t.Error("stored")
	}
	close(hold)
	j.deps.WithTimeout = context.WithTimeout
	if _, counts, stored := j.Flush(context.Background(), time.Minute); !stored || len(o.bodies(methodAppend)) != 1 || !strings.Contains(string(counts), `"droppedEntries":0`) {
		t.Errorf("%s", counts)
	}
}
