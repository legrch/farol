package route

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// asked runs one Stop and returns where its answer arrives.
func asked(q *Queue, ctx context.Context) <-chan turn.Stop {
	answer := make(chan turn.Stop, 1)
	go func() { answer <- q.Stop(ctx, "t", 7) }()
	return answer
}

func within(t *testing.T, answer <-chan turn.Stop) turn.Stop {
	t.Helper()
	select {
	case got := <-answer:
		return got
	case <-time.After(5 * time.Second):
		t.Fatal("no answer")
		return ""
	}
}

func taken(t *testing.T, q *Queue) wire.ChatRouteNext {
	t.Helper()
	item, busy := q.take(ctx)
	if busy {
		t.Fatal("busy")
	}
	return item
}

func TestAStopReturnsTheDesktopsAnswerOnce(t *testing.T) {
	q := NewQueue()
	answer := asked(q, ctx)
	item := taken(t, q)
	if item.Stop == nil || *item.Stop != (wire.ChatRouteStop{Request: "1", Thread: "t", Epoch: "7"}) {
		t.Fatal(item)
	}
	if q.reply("2", turn.StopCancelled) || !q.reply("1", turn.StopIdle) || q.reply("1", turn.StopCancelled) {
		t.Fatal("replies")
	}
	if got := within(t, answer); got != turn.StopIdle {
		t.Fatal(got)
	}
}

// The bound, the context and an item nobody took all end unknown; what comes
// after is refused and the item is not handed out.
func TestAStopWithoutAnAnswerIsUnknown(t *testing.T) {
	q := NewQueue()
	q.stopWait, q.pollWait = 20*time.Millisecond, 20*time.Millisecond
	if got := within(t, asked(q, ctx)); got != turn.StopUnknown {
		t.Fatal("never taken", got)
	}
	if item := taken(t, q); item != (wire.ChatRouteNext{}) || q.reply("1", turn.StopCancelled) {
		t.Fatal("never taken", item)
	}
	q.stopWait = time.Hour
	gone, cancel := context.WithCancel(ctx)
	answer := asked(q, gone)
	q.pollWait = 5 * time.Second
	item := taken(t, q)
	cancel()
	if got := within(t, answer); got != turn.StopUnknown || q.reply(item.Stop.Request, turn.StopCancelled) {
		t.Fatal("context ended", got)
	}
	if got := q.Stop(gone, "t", 1); got != turn.StopUnknown || len(q.items) != 0 {
		t.Fatal("ended before", got, q.items)
	}
}

// An item that was not handed out cannot be answered.
func TestAnItemNobodyTookCannotBeAnswered(t *testing.T) {
	q := NewQueue()
	gone, cancel := context.WithCancel(ctx)
	answer := asked(q, gone)
	deadline := time.Now().Add(5 * time.Second)
	for {
		q.mu.Lock()
		queued := len(q.items)
		q.mu.Unlock()
		if queued == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("not queued")
		}
		time.Sleep(time.Millisecond)
	}
	if q.reply("1", turn.StopCancelled) {
		t.Fatal("answered before it was handed out")
	}
	cancel()
	within(t, answer)
}

// One consumer: a second poll is refused while one waits, and each item goes out
// once, oldest first. Ending a turn never waits for a poll.
func TestOnePollAtATimeTakesEachItemOnce(t *testing.T) {
	h := newHarness(t)
	q := h.queue
	q.pollWait = 5 * time.Second
	for turnID := turn.ID(1); turnID <= 3; turnID++ {
		q.Ended(turn.Ending{Turn: turnID, Round: 4, Code: turn.TurnExpired})
	}
	for _, want := range []string{"1", "2", "3"} {
		h.expect("next", `{}`, `{"ended":{"turn":"`+want+`","round":"4","code":"FAROL_TURN_EXPIRED"}}`)
	}
	waiting := make(chan string, 1)
	go func() { waiting <- h.call("next", `{}`) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		q.mu.Lock()
		polling := q.polling
		q.mu.Unlock()
		if polling {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no poll")
		}
		time.Sleep(time.Millisecond)
	}
	h.expect("next", `{}`, "refused route_next_busy")
	q.Ended(turn.Ending{Turn: 5, Round: 6, Code: turn.ProviderClosed})
	if got := <-waiting; got != `{"ended":{"turn":"5","round":"6","code":"FAROL_PROVIDER_CLOSED"}}` {
		t.Fatal(got)
	}
	q.pollWait = 20 * time.Millisecond
	h.expect("next", `{}`, `{}`)
}

// However many writes are announced, one changed item waits; once it is taken,
// the next write queues another.
func TestChangesAreOneItemUntilItIsTaken(t *testing.T) {
	q := NewQueue()
	q.pollWait = 20 * time.Millisecond
	for range 100 {
		q.Changed()
	}
	q.Ended(turn.Ending{Turn: 1, Round: 2, Code: turn.TurnExpired})
	q.Changed()
	if len(q.items) != 2 {
		t.Fatal(q.items)
	}
	if item := taken(t, q); item.Changed == nil || !*item.Changed {
		t.Fatal(item)
	}
	q.Changed()
	if first, second := taken(t, q), taken(t, q); first.Ended == nil || second.Changed == nil {
		t.Fatal(first, second)
	}
	if item := taken(t, q); item != (wire.ChatRouteNext{}) {
		t.Fatal(item)
	}
}

// A poll whose transport ended takes nothing.
func TestAnEndedPollTakesNothing(t *testing.T) {
	q := NewQueue()
	q.Ended(turn.Ending{Turn: 1, Round: 2, Code: turn.TurnExpired})
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if item, busy := q.take(gone); busy || item != (wire.ChatRouteNext{}) || len(q.items) != 1 {
		t.Fatal(item, busy, q.items)
	}
}
