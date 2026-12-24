package tunnel

import (
	"context"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestQueueGivesItemsInOrderAndOnce(t *testing.T) {
	q := newQueue()
	if got := q.take(context.Background(), time.Millisecond); got != (item{}) {
		t.Fatal("an item from an empty queue", got)
	}
	first, second := &wire.ComputerTunnelDone{Job: "1"}, &wire.ComputerTunnelReport{Source: "connector-tunnel"}
	q.push(item{done: first})
	q.push(item{report: second})
	for _, want := range []item{{done: first}, {report: second}, {}} {
		if got := q.take(context.Background(), time.Millisecond); got != want {
			t.Fatal(got, want)
		}
	}
}

func TestQueueWakesAWaiter(t *testing.T) {
	q := newQueue()
	taken := make(chan item)
	go func() { taken <- q.take(context.Background(), time.Minute) }()
	done := &wire.ComputerTunnelDone{Job: "1"}
	q.push(item{done: done})
	if got := <-taken; got.done != done {
		t.Fatal(got)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if got := q.take(cancelled, time.Minute); got != (item{}) {
		t.Fatal(got)
	}
}
