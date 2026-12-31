package agent_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/agent"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type answer struct {
	result *agent.PrepareResult
	err    error
}

// waiter closes waiting once the service waits on the caller's context.
type waiter struct {
	context.Context
	waiting chan struct{}
}

func (w waiter) Done() <-chan struct{} {
	close(w.waiting)
	return w.Context.Done()
}

// ask prepares in the background and returns once the caller waits.
func ask(t *testing.T, ctx context.Context, service *agent.Service) <-chan answer {
	t.Helper()
	caller := waiter{ctx, make(chan struct{})}
	answered := make(chan answer, 1)
	go func() {
		result, err := service.Prepare(caller, agent.PrepareQuery{})
		answered <- answer{result, err}
	}()
	await(t, caller.waiting)
	return answered
}

func await[T any](t *testing.T, from <-chan T) T {
	t.Helper()
	select {
	case value := <-from:
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("nothing came")
		panic("unreachable")
	}
}

// held keeps Ensure until it is released or its context ends.
func (w *world) held() (entered chan struct{}, release chan struct{}) {
	entered, release = make(chan struct{}, 4), make(chan struct{})
	w.ensure = func(ctx context.Context) error {
		entered <- struct{}{}
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return entered, release
}

func TestPrepareProvesTheAskingCodexAndThenTheManagedOne(t *testing.T) {
	w := newWorld()
	got, err := w.service(t).Prepare(context.Background(), agent.PrepareQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Program.Path != served.Path || got.Program.SHA256 != served.SHA256 || got.Server != w.server {
		t.Fatal(got)
	}
	want := client.CodexHost{Executable: saved.Path, SHA256: saved.SHA256, Socket: codex.ControlSocket(home), Home: home}
	if len(w.asked) != 1 || w.asked[0] != want || w.budget != 40*time.Second {
		t.Fatal(w.asked, w.budget)
	}
	if len(w.calls) != 3 || w.calls[0] != "select "+saved.Path || w.calls[1] != "ensure" || w.calls[2] != "select "+served.Path {
		t.Fatal(w.calls)
	}
}

func TestPrepareRefusesAManagedProgramThatIsNotProven(t *testing.T) {
	notDelegable := &codex.Failure{Code: codex.InterruptLacking}
	for name, c := range map[string]struct {
		managed codex.Probed
		err     error
		code    string
	}{
		"not delegable":  {err: notDelegable, code: codex.InterruptLacking},
		"other path":     {managed: codex.Probed{Path: saved.Path, SHA256: served.SHA256}, code: codex.Incompatible},
		"other contents": {managed: codex.Probed{Path: served.Path, SHA256: saved.SHA256}, code: codex.Incompatible},
	} {
		w := newWorld()
		w.selected = func(_ context.Context, expected codex.Expected) (codex.Probed, error) {
			if expected == served {
				return c.managed, c.err
			}
			return codex.Probed{Path: expected.Path, SHA256: expected.SHA256}, nil
		}
		_, err := w.service(t).Projects(context.Background(), agent.ProjectsQuery{})
		var failure *codex.Failure
		if !errors.As(err, &failure) || failure.Code != c.code || w.count("attach") != 0 {
			t.Error(name, err)
		}
	}
}

func TestPermissionWithdrawnAfterTheFirstProofStartsNoServer(t *testing.T) {
	for name, change := range map[string]func(*publication.AgentFacts){
		"commands":        func(f *publication.AgentFacts) { f.Grant.FullShell = false },
		"approval":        func(f *publication.AgentFacts) { f.Grant.Generation++ },
		"host":            func(f *publication.AgentFacts) { f.Host.SHA256 = "other" },
		"host generation": func(f *publication.AgentFacts) { f.HostGeneration++ },
	} {
		w := newWorld()
		w.selected = func(_ context.Context, expected codex.Expected) (codex.Probed, error) {
			w.change(change)
			return codex.Probed{Path: expected.Path, SHA256: expected.SHA256}, nil
		}
		_, err := w.service(t).Prepare(context.Background(), agent.PrepareQuery{})
		if !errors.Is(err, task.ErrUnavailable) || w.count("ensure") != 0 {
			t.Error(name, err, w.calls)
		}
	}
}

func TestCallersAtOnceShareOnePreparationAndAFinishedOneIsNotKept(t *testing.T) {
	w := newWorld()
	entered, release := w.held()
	service := w.service(t)
	first := ask(t, context.Background(), service)
	await(t, entered)
	second := ask(t, context.Background(), service)
	close(release)
	for _, answered := range []<-chan answer{first, second} {
		if got := await(t, answered); got.err != nil || got.result.Program.Path != served.Path {
			t.Fatal(got)
		}
	}
	if w.count("ensure") != 1 {
		t.Fatal(w.calls)
	}
	if _, err := service.Prepare(context.Background(), agent.PrepareQuery{}); err != nil || w.count("ensure") != 2 {
		t.Fatal(err, w.calls)
	}
}

func TestACallerUnderOtherFactsDoesNotTakeTheAnswer(t *testing.T) {
	w := newWorld()
	entered, release := w.held()
	service := w.service(t)
	first := ask(t, context.Background(), service)
	await(t, entered)
	w.change(func(f *publication.AgentFacts) { f.Grant.Generation++ })
	second := ask(t, context.Background(), service)
	close(release)
	if got := await(t, first); got.err != nil {
		t.Fatal(got.err)
	}
	if got := await(t, second); !errors.Is(got.err, task.ErrUnavailable) || got.result != nil {
		t.Fatal(got)
	}
}

func TestACallerThatLeavesDoesNotEndThePreparation(t *testing.T) {
	w := newWorld()
	entered, release := w.held()
	service := w.service(t)
	ctx, leave := context.WithCancel(context.Background())
	first := ask(t, ctx, service)
	await(t, entered)
	leave()
	var failure *codex.Failure
	if got := await(t, first); !errors.As(got.err, &failure) || failure.Code != "CODEX_AGENT_PREPARING" {
		t.Fatal(got.err)
	}
	next := ask(t, context.Background(), service)
	close(release)
	if got := await(t, next); got.err != nil || got.result.Server != w.server || w.count("ensure") != 1 {
		t.Fatal(got, w.calls)
	}
}

func TestTheBudgetCutsAPreparation(t *testing.T) {
	w := newWorld()
	entered, _ := w.held()
	service := w.service(t)
	first := ask(t, context.Background(), service)
	await(t, entered)
	w.mu.Lock()
	expire := w.expired
	w.mu.Unlock()
	expire()
	if got := await(t, first); !errors.Is(got.err, task.ErrUnavailable) || w.count("select "+served.Path) != 0 {
		t.Fatal(got.err, w.calls)
	}
}

func TestTheEndOfTheLifetimeCutsAPreparation(t *testing.T) {
	w := newWorld()
	entered, _ := w.held()
	lifetime, end := context.WithCancel(context.Background())
	service, err := agent.New(lifetime, w.dependencies())
	if err != nil {
		t.Fatal(err)
	}
	first := ask(t, context.Background(), service)
	await(t, entered)
	end()
	if got := await(t, first); !errors.Is(got.err, task.ErrUnavailable) {
		t.Fatal(got.err)
	}
	if _, err := service.Prepare(context.Background(), agent.PrepareQuery{}); !errors.Is(err, task.ErrUnavailable) || w.count("ensure") != 1 {
		t.Fatal(err, w.calls)
	}
}

// left is a context that has ended by the second time it is looked at.
type left struct {
	waiter
	looks *int
}

func (l left) Err() error {
	if *l.looks++; *l.looks > 1 {
		return context.Canceled
	}
	return nil
}

func TestACallerWhoseContextEndedBeginsAndJoinsNoPreparation(t *testing.T) {
	w := newWorld()
	service := w.service(t)
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	refused := func() {
		t.Helper()
		if _, err := service.Prepare(gone, agent.PrepareQuery{}); err != task.ErrUnavailable {
			t.Fatal(err)
		}
	}
	refused()
	if w.count("select "+saved.Path) != 0 {
		t.Fatal("began a preparation", w.calls)
	}
	entered, release := w.held()
	first := ask(t, context.Background(), service)
	await(t, entered)
	refused() // It joins none either.
	close(release)
	if got := await(t, first); got.err != nil {
		t.Fatal(got.err)
	}
	// So it is in the round after one that found nothing: that caller begins no
	// preparation of its own.
	looking, found := make(chan struct{}), make(chan struct{})
	w.find = func(context.Context) (bool, error) {
		close(looking)
		<-found
		return false, nil
	}
	go func() {
		_, _ = service.Stored(context.Background(), agent.StoredQuery{Binding: stored()})
	}()
	await(t, looking)
	caller := left{waiter{context.Background(), make(chan struct{})}, new(int)}
	answered := make(chan error, 1)
	ensured := w.count("ensure")
	go func() {
		_, err := service.Prepare(caller, agent.PrepareQuery{})
		answered <- err
	}()
	await(t, caller.waiting)
	close(found)
	if err := await(t, answered); err != task.ErrUnavailable || w.count("ensure") != ensured {
		t.Fatal(err, w.calls)
	}
}
