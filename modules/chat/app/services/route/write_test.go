package route

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/modules/chat/domain/turn"
)

// A settlement decided after a Cancel's result must not reach the registry
// before it, however long that write takes.
func TestRegistryWritesOfAThreadLeaveInTransitionOrder(t *testing.T) {
	w := newWorld(t)
	w.strict = false
	r := w.sent("t", "a")
	writing, release := make(chan struct{}), make(chan struct{})
	w.at["tasks.finish"] = func() {
		close(writing)
		<-release
	}
	cancelled := make(chan turn.Stop, 1)
	go func() { cancelled <- w.cancel("t", r.epoch) }()
	got(t, writing)
	before := w.line("t")
	settled := make(chan *SettleResult, 1)
	go func() { settled <- w.settle(r, turn.PageUnknown) }()
	w.eventually("the settlement took its place", func() bool { return w.line("t") != before })
	// The next turn of the thread waits behind both.
	next := make(chan *BeginResult, 1)
	second := w.admitted("t", "b")
	before = w.line("t")
	go func() {
		begun, _ := w.service.Begin(ctx, BeginCommand{second.Turn})
		next <- begun
	}()
	w.eventually("the next begin took its place", func() bool { return w.line("t") != before })
	// Another thread does not wait.
	w.started("u", "a")
	time.Sleep(50 * time.Millisecond)
	if seen := w.tasks.seen(); slices.Contains(seen, "settle t 1 outcome_unknown") || slices.Contains(seen, "begin t 2") {
		t.Fatal("a later write passed an unfinished one", seen)
	}
	close(release)
	got(t, cancelled)
	got(t, settled)
	got(t, next)
	order := slices.DeleteFunc(w.tasks.seen(), func(call string) bool { return strings.Contains(call, " u ") })
	want := []string{"begin t 1", "launch t 1", "start t 1", "finish t 1 cancelled", "settle t 1 outcome_unknown", "begin t 2"}
	if !slices.Equal(order, want) || len(w.tasks.faults) != 0 {
		t.Fatal(order, w.tasks.faults)
	}
}

// A caller that gave up does not keep a write from leaving.
func TestWritesOutliveTheirCaller(t *testing.T) {
	w := newWorld(t)
	r := w.started("t", "a")
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := w.service.Settle(gone, SettleCommand{r.id, turn.Page{State: turn.PageNotSubmitted}}); err != nil {
		t.Fatal(err)
	}
	if w.records.has(keyOf("t", "a")) || w.tasks.wrote("t") != "idle" {
		t.Fatal(w.tasks.wrote("t"))
	}
}
