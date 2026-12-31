package agent_test

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/services/agent"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestCloseCutsThePreparationWaitsForItAndRefusesLaterCalls(t *testing.T) {
	w := newWorld()
	entered := make(chan struct{})
	ended := false
	w.ensure = func(ctx context.Context) error {
		close(entered)
		<-ctx.Done()
		ended = true
		return ctx.Err()
	}
	service := w.service(t)
	first := ask(t, context.Background(), service)
	await(t, entered)
	if _, err := service.Close(context.Background(), agent.CloseCommand{}); err != nil || !ended {
		t.Fatal(err, ended)
	}
	if got := await(t, first); !errors.Is(got.err, task.ErrUnavailable) {
		t.Fatal(got.err)
	}
	calls := len(w.calls)
	_, prepared := service.Prepare(context.Background(), agent.PrepareQuery{})
	_, listed := service.Projects(context.Background(), agent.ProjectsQuery{})
	if !errors.Is(prepared, task.ErrUnavailable) || !errors.Is(listed, task.ErrUnavailable) || len(w.calls) != calls {
		t.Fatal(prepared, listed, w.calls)
	}
	if _, err := service.Close(context.Background(), agent.CloseCommand{}); err != nil {
		t.Fatal(err)
	}
}
