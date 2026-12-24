package continuity

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

type put struct {
	answer wire.ChatSessionAnswer
	err    error
}

func asked(q *queue, ctx context.Context, out *question, bound time.Duration) chan put {
	done := make(chan put, 1)
	go func() {
		answer, err := q.put(ctx, out, bound)
		done <- put{answer, err}
	}()
	return done
}

func taken(t *testing.T, q *queue) wire.ChatSessionNext {
	t.Helper()
	item, busy := q.take(context.Background())
	if busy {
		t.Fatal("busy")
	}
	return item
}

func TestQueue(t *testing.T) {
	q := newQueue()
	out := &question{ask: wire.ChatSessionAsk{Kind: "open"}, blob: make([]byte, partBytes+1)}
	noted := 0
	out.note = func(client.PageTurn) error { noted++; return nil }
	done := asked(q, context.Background(), out, 0)
	item := taken(t, q)
	id := item.Ask.Ask
	for index, size := range []int{partBytes, 1} {
		if data, ok := q.part(id, uint32(index)); !ok || len(data) != size {
			t.Fatal(index, len(data))
		}
	}
	if _, ok := q.part(id, 2); ok {
		t.Fatal("past the end")
	}
	if q.noted(id, client.PageTurn{}) != nil || noted != 1 {
		t.Fatal("a note of an open ask is recorded")
	}
	if !q.reply(wire.ChatSessionAnswer{Ask: id}) || q.reply(wire.ChatSessionAnswer{Ask: id}) {
		t.Fatal("one answer each")
	}
	if got := <-done; got.err != nil {
		t.Fatal(got.err)
	}
	if q.noted(id, client.PageTurn{}) != errLost || noted != 1 {
		t.Fatal("nothing is noted after the answer")
	}

	// A queued ask was never handed out, so nothing answers it, and a caller
	// that gives up takes it back.
	ctx, cancel := context.WithCancel(context.Background())
	done = asked(q, ctx, &question{}, 0)
	for {
		q.mu.Lock()
		queued := len(q.items)
		q.mu.Unlock()
		if queued == 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if q.reply(wire.ChatSessionAnswer{Ask: "2"}) {
		t.Fatal("answered before it was taken")
	}
	cancel()
	if got := <-done; got.err != errUntaken || len(q.items) != 0 || len(q.asks) != 0 {
		t.Fatal(got, q.items)
	}

	q.takeWait = time.Millisecond
	if got := <-asked(q, context.Background(), &question{}, 0); got.err != errUntaken {
		t.Fatal("an ask nobody takes ends", got)
	}
	q.takeWait = time.Minute
	done = asked(q, context.Background(), &question{}, 20*time.Millisecond)
	taken(t, q)
	if got := <-done; got.err != errLost {
		t.Fatal("a quick ask ends", got)
	}

	q.show(wire.ChatSessionView{Task: "a", Epoch: "1"})
	q.show(wire.ChatSessionView{Task: "b", Epoch: "1"})
	q.show(wire.ChatSessionView{Task: "a", Epoch: "2"})
	if first, second := taken(t, q), taken(t, q); first.View.Task != "b" || second.View.Epoch != "2" {
		t.Fatal("the newest view of each task", first.View, second.View)
	}
	q.pollWait = time.Millisecond
	if item := taken(t, q); item.Ask != nil || item.View != nil {
		t.Fatal("an empty poll", item)
	}

	done = asked(q, context.Background(), &question{}, 0)
	q.pollWait = time.Minute
	taken(t, q)
	ctx, cancel = context.WithCancel(context.Background())
	go func() { <-done; cancel() }()
	q.polling = true
	if _, busy := q.take(ctx); !busy {
		t.Fatal("one consumer")
	}
	q.polling = false
	cancel()
	q.quiesce()
	if _, err := q.put(context.Background(), &question{}, 0); err != errUntaken {
		t.Fatal("nothing is asked of a closing process")
	}
}

// A close waits for no timer: every ask ends, also one whose caller cannot give
// it up, and says whether the desktop had it.
func TestQuiesceEndsEveryWaitingAsk(t *testing.T) {
	q := newQueue()
	detached := context.WithoutCancel(context.Background())
	had := asked(q, detached, &question{}, quickWait)
	taken(t, q)
	queued := asked(q, detached, &question{}, 0)
	for {
		q.mu.Lock()
		waiting := len(q.items)
		q.mu.Unlock()
		if waiting == 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	q.quiesce()
	q.quiesce()
	for _, c := range []struct {
		done <-chan put
		want error
	}{{had, errLost}, {queued, errUntaken}} {
		select {
		case got := <-c.done:
			if got.err != c.want {
				t.Fatal(got, c.want)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("an ask outlived the close", c.want)
		}
	}
}

func TestEndsTheAskOfADesktopThatStoppedPolling(t *testing.T) {
	q := newQueue()
	q.silenceWait, q.pollWait = 100*time.Millisecond, time.Millisecond
	// A turn on a page has no bound of its own.
	done := asked(q, context.Background(), &question{}, 0)
	taken(t, q)
	for started := time.Now(); time.Since(started) < 3*q.silenceWait; time.Sleep(5 * time.Millisecond) {
		q.take(context.Background())
		select {
		case got := <-done:
			t.Fatal("ended while its desktop was polling", got)
		default:
		}
	}
	select {
	case got := <-done:
		if got.err != errLost {
			t.Fatal(got)
		}
	case <-time.After(10 * q.silenceWait):
		t.Fatal("the ask outlived its desktop")
	}
}
