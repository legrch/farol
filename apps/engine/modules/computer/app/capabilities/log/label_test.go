package log

import (
	"context"
	"testing"
	"time"
)

func TestAnOldAnswerAboutNamesIsNotKept(t *testing.T) {
	o := newOwner()
	j, _, _ := opened(t, o)
	<-o.arrived
	slow := reply{
		status: "ok",
		data:   `{"workspaces":[{"id":"w","label":"Old"}]}`,
		hold:   make(chan struct{}),
	}
	o.scripted[methodLabels] = []reply{slow}
	j.deps.WithTimeout = func(ctx context.Context, _ time.Duration) (context.Context, context.CancelFunc) {
		return context.WithCancel(ctx)
	}
	got := make(chan string, 1)
	go func() { got <- j.Label(context.Background(), "w") }()
	<-o.arrived
	if name := j.Label(context.Background(), "w"); name != "Mine" {
		t.Fatal(name)
	}
	close(slow.hold)
	if name := <-got; name != "Mine" {
		t.Error("an older answer replaced a newer one:", name)
	}
}
