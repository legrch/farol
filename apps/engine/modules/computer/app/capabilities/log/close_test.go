package log

import (
	"context"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func TestCloseStoresWhatIsLeftAndTakesNoMore(t *testing.T) {
	o := newOwner()
	j, _, _ := opened(t, o)
	j.record(numbered(1), true)
	j.Close(context.Background())
	j.Begin(clientport.LogCall{})(ok())
	last := o.bodies(methodFlush)
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(last) != 1 || !last[0].Flag("closing") || j.queue.counts.dropped != 2 || len(j.queue.entries) != 0 {
		t.Errorf("%d flushes, %+v", len(last), j.queue)
	}
}

// A pump that comes to run only after the close sends nothing.
func TestNothingIsSentAfterTheClose(t *testing.T) {
	o := newOwner()
	j, _, _ := opened(t, o)
	j.Close(context.Background())
	j.Begin(clientport.LogCall{})(ok())
	j.mu.Lock()
	j.pump()
	j.mu.Unlock()
	for limit := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		j.mu.Lock()
		pumping := j.pumping
		j.mu.Unlock()
		if !pumping {
			break
		}
		if time.Now().After(limit) {
			t.Fatal("the pump goes on")
		}
	}
	if sent := o.bodies(methodAppend); len(sent) != 0 {
		t.Errorf("%d batches after the close", len(sent))
	}
}
