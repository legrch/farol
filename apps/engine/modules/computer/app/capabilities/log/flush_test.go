package log

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestAFlushSaysWhetherAllIsStored(t *testing.T) {
	for name, test := range map[string]struct {
		append []reply
		flush  []reply
		want   bool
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
		if flushed := j.Flush(context.Background(), time.Minute); flushed.OK != test.want {
			t.Errorf("%s: %v", name, flushed.OK)
		}
	}
}

func TestAFlushAsksAgainUntilItIsTaken(t *testing.T) {
	o := newOwner()
	o.scripted[methodFlush] = []reply{{status: "unavailable", code: "capability_unavailable"}}
	j, timers, _ := opened(t, o)
	stored := make(chan bool, 1)
	go func() { flushed := j.Flush(context.Background(), time.Minute); stored <- flushed.OK }()
	fire(t, timers, flushAgain)
	if !<-stored || len(o.bodies(methodFlush)) != 2 {
		t.Error(len(o.bodies(methodFlush)))
	}
}
