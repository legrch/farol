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

func TestCloseSaysUnknownOfAPreparationThatDoesNotEnd(t *testing.T) {
	w := newWorld()
	entered, release := make(chan struct{}), make(chan struct{})
	w.ensure = func(context.Context) error {
		close(entered)
		<-release
		return nil
	}
	service := w.service(t)
	first := ask(t, context.Background(), service)
	await(t, entered)
	ended, stop := context.WithCancel(context.Background())
	stop()
	closing := func() <-chan error {
		out := make(chan error, 1)
		go func() {
			_, err := service.Close(ended, agent.CloseCommand{})
			out <- err
		}()
		return out
	}
	for range 2 {
		if err := await(t, closing()); err != task.ErrUnknown {
			close(release)
			t.Fatal(err)
		}
	}
	close(release)
	await(t, first)
	if _, err := service.Close(context.Background(), agent.CloseCommand{}); err != nil {
		t.Fatal(err)
	}
}
