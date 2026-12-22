package profile

import (
	"context"
	"testing"

	"github.com/legrch/farol/modules/task/app/port"
	"github.com/legrch/farol/modules/task/domain/task"
)

func TestRetainedIsACopyThatAnswersAfterCloseAndCancellation(t *testing.T) {
	f := newFixture(t)
	f.selected(t, f.turn())
	got := f.retained(t, "task")
	byScope, err := f.service.Retained(context.Background(), RetainedQuery{Scopes: []port.CurrentBinding{f.turn().Scope}})
	if err != nil || byScope.Selected["task"] == nil || len(byScope.Selected) != 1 {
		t.Fatal("scope did not name its Task", byScope, err)
	}
	clear(got.Clients)
	clear(got.Selected["task"].Turns)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.service.Close(context.Background(), CloseCommand{}); err != nil {
		t.Fatal(err)
	}
	again, err := f.service.Retained(ctx, RetainedQuery{TaskIDs: []string{"task"}})
	if err != nil || !again.Closed || len(again.Clients) != 1 || len(again.Selected["task"].Turns) != 1 || again.Routes != 1 {
		t.Fatal("observation changed the lifetime", again, err)
	}
	var absent *Service
	if out, err := absent.Retained(ctx, RetainedQuery{}); out != nil || err != task.ErrUnavailable {
		t.Fatal(out, err)
	}
}
