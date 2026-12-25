package continuity

import (
	"context"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func taken(t *testing.T, q *queue) wire.ChatSessionNext {
	t.Helper()
	item, busy := q.take(context.Background())
	if busy {
		t.Fatal("busy")
	}
	return item
}

func TestTheQueueHoldsTheNewestViewOfATaskAndEveryResult(t *testing.T) {
	q := newQueue()
	q.show(wire.ChatSessionView{Task: "a", Epoch: "1"})
	q.done(wire.ChatSessionDone{Job: "1"})
	q.show(wire.ChatSessionView{Task: "b", Epoch: "1"})
	q.done(wire.ChatSessionDone{Job: "2"})
	q.show(wire.ChatSessionView{Task: "a", Epoch: "2"})
	if item := taken(t, q); item.Done == nil || item.Done.Job != "1" {
		t.Fatalf("%+v", item)
	}
	if item := taken(t, q); item.View == nil || item.View.Task != "b" {
		t.Fatalf("%+v", item)
	}
	if item := taken(t, q); item.Done == nil || item.Done.Job != "2" {
		t.Fatalf("%+v", item)
	}
	if item := taken(t, q); item.View == nil || item.View.Task != "a" || item.View.Epoch != "2" {
		t.Fatalf("%+v", item)
	}
	q.pollWait = time.Millisecond
	if item := taken(t, q); item.Done != nil || item.View != nil {
		t.Fatalf("an empty poll: %+v", item)
	}
}

// polls starts a poll and returns once it is waiting.
func polls(ctx context.Context, q *queue) chan wire.ChatSessionNext {
	out := make(chan wire.ChatSessionNext, 1)
	go func() {
		item, _ := q.take(ctx)
		out <- item
	}()
	for {
		q.mu.Lock()
		waiting := q.polling
		q.mu.Unlock()
		if waiting {
			return out
		}
		time.Sleep(time.Millisecond)
	}
}

func ends(t *testing.T, poll chan wire.ChatSessionNext) wire.ChatSessionNext {
	t.Helper()
	select {
	case item := <-poll:
		return item
	case <-time.After(5 * time.Second):
		t.Fatal("the poll still waits")
		return wire.ChatSessionNext{}
	}
}

func TestOnePollWaitsForTheNextItem(t *testing.T) {
	q := newQueue()
	q.pollWait = time.Minute
	poll := polls(context.Background(), q)
	if _, busy := q.take(context.Background()); !busy {
		t.Fatal("two polls at once")
	}
	q.done(wire.ChatSessionDone{Job: "1"})
	if item := ends(t, poll); item.Done == nil {
		t.Fatalf("%+v", item)
	}
}

// Its answer would reach nobody, so the item stays for the next one.
func TestAPollWhoseCallerIsGoneTakesNothing(t *testing.T) {
	q := newQueue()
	q.pollWait = time.Minute
	ctx, cancel := context.WithCancel(context.Background())
	poll := polls(ctx, q)
	cancel()
	ends(t, poll)
	q.done(wire.ChatSessionDone{Job: "1"})
	if item, _ := q.take(ctx); item.Done != nil {
		t.Fatalf("%+v", item)
	}
	if item := taken(t, q); item.Done == nil {
		t.Fatal("the item is lost")
	}
}

func TestAClosingProcessKeepsNoPollWaiting(t *testing.T) {
	q := newQueue()
	q.pollWait = time.Minute
	poll := polls(context.Background(), q)
	q.quiesce()
	q.quiesce()
	ends(t, poll)
	// What is queued is still handed out, and the next poll does not wait.
	q.done(wire.ChatSessionDone{Job: "1"})
	if item := taken(t, q); item.Done == nil {
		t.Fatal("the result is lost")
	}
	ends(t, func() chan wire.ChatSessionNext {
		out := make(chan wire.ChatSessionNext, 1)
		go func() { item, _ := q.take(context.Background()); out <- item }()
		return out
	}())
}
