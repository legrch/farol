package profile

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestRetainedIsACopyThatAnswersAfterCloseAndCancellation(t *testing.T) {
	f := newFixture(t)
	f.selected(t, f.turn())
	got, err := f.service.Retained(context.Background(), RetainedQuery{TaskIDs: []string{"task"}, Clients: true})
	if err != nil {
		t.Fatal(err)
	}
	byScope, err := f.service.Retained(context.Background(), RetainedQuery{Scopes: []task.CurrentBinding{f.turn().Scope}})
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
	again, err := f.service.Retained(ctx, RetainedQuery{TaskIDs: []string{"task"}, Clients: true})
	if err != nil || !again.Closed || len(again.Clients) != 1 || len(again.Selected["task"].Turns) != 1 || again.Routes != 1 {
		t.Fatal("observation changed the lifetime", again, err)
	}
	var absent *Service
	if out, err := absent.Retained(ctx, RetainedQuery{}); out != nil || err != task.ErrUnavailable {
		t.Fatal(out, err)
	}
}

func TestRetainedCopiesOnlyWhatTheQueryNames(t *testing.T) {
	f := newFixture(t)
	first, next := f.turn(), f.turn()
	next.Scope.TaskEpoch, next.Scope.TurnID = 2, "next"
	f.selected(t, first)
	f.selected(t, next)
	ctx := context.Background()
	absent := first.Scope
	absent.TurnID = "absent"
	for name, c := range map[string]struct {
		query RetainedQuery
		turns []task.CurrentBinding
	}{
		"scope":    {RetainedQuery{Scopes: []task.CurrentBinding{first.Scope}}, []task.CurrentBinding{first.Scope}},
		"scopes":   {RetainedQuery{Scopes: []task.CurrentBinding{first.Scope, next.Scope}}, []task.CurrentBinding{first.Scope, next.Scope}},
		"absent":   {RetainedQuery{Scopes: []task.CurrentBinding{absent}}, nil},
		"task":     {RetainedQuery{TaskIDs: []string{"task"}}, []task.CurrentBinding{first.Scope, next.Scope}},
		"both":     {RetainedQuery{TaskIDs: []string{"task"}, Scopes: []task.CurrentBinding{first.Scope}}, []task.CurrentBinding{first.Scope, next.Scope}},
		"siblings": {RetainedQuery{Scopes: []task.CurrentBinding{first.Scope}, Siblings: true}, []task.CurrentBinding{first.Scope, next.Scope}},
	} {
		got, err := f.service.Retained(ctx, c.query)
		if err != nil || got.Selected["task"] == nil || len(got.Selected["task"].Turns) != len(c.turns) {
			t.Fatal(name, "copied other turns", got.Selected["task"], err)
		}
		for _, scope := range c.turns {
			if got.Selected["task"].Turns[scope].Route == nil {
				t.Fatal(name, "lost a named turn", scope)
			}
		}
		if got.Clients != nil {
			t.Fatal(name, "copied clients nobody asked for")
		}
	}
	if got, err := f.service.Retained(ctx, RetainedQuery{Clients: true}); err != nil || len(got.Clients) != 1 || got.Clients[f.opened[0]] != "task" || len(got.Selected) != 0 {
		t.Fatal("asked clients not copied", got, err)
	}
	other := first.Scope
	other.TaskID = "other"
	if f.service.route(first.Scope) != repo.SelectedJournal(f.routes[0]) || f.service.route(next.Scope) != repo.SelectedJournal(f.routes[1]) || f.service.route(absent) != nil || f.service.route(other) != nil {
		t.Fatal("lookup is not exact")
	}
}
