package agent_test

import (
	"context"
	"errors"
	"testing"

	agentcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/agent"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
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
	agents := w.capability(t)
	first := ask(t, context.Background(), agents)
	await(t, entered)
	if err := agents.Close(context.Background()); err != nil || !ended {
		t.Fatal(err, ended)
	}
	if got := await(t, first); !errors.Is(got.err, domain.ErrUnavailable) {
		t.Fatal(got.err)
	}
	calls := len(w.calls)
	_, prepared := agents.Prepare(context.Background())
	_, listed := agents.Projects(context.Background())
	if !errors.Is(prepared, domain.ErrUnavailable) || !errors.Is(listed, domain.ErrUnavailable) || len(w.calls) != calls {
		t.Fatal(prepared, listed, w.calls)
	}
	if err := agents.Close(context.Background()); err != nil {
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
	agents := w.capability(t)
	first := ask(t, context.Background(), agents)
	await(t, entered)
	ended, stop := context.WithCancel(context.Background())
	stop()
	closing := func() <-chan error {
		out := make(chan error, 1)
		go func() {
			err := agents.Close(ended)
			out <- err
		}()
		return out
	}
	for range 2 {
		if err := await(t, closing()); err != domain.ErrUnknown {
			close(release)
			t.Fatal(err)
		}
	}
	close(release)
	await(t, first)
	if err := agents.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestCloseUnusedLaunchStartsNothingAndNeedsNoBudget(t *testing.T) {
	w := newWorld()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, lifetime := range []context.Context{context.Background(), ctx} {
		agents := agentcap.New(lifetime, w.dependencies())
		if err := agents.Close(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := agents.Prepare(context.Background()); !errors.Is(err, domain.ErrUnavailable) {
			t.Fatal(err)
		}
	}
	if len(w.calls) != 0 {
		t.Fatal(w.calls)
	}
}
