package agent_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	agentcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/agent"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

var interruptProof = codex.Witness{
	BaseSchemaSHA256: "schema",
	SchemaSHA256:     "interrupt",
}

// program is a probe of the expected file that proves an interrupt. A search,
// which expects none, finds the saved one.
func program(expected codex.Expected) codex.Probed {
	if expected == (codex.Expected{}) {
		expected = saved
	}
	return codex.Probed{
		Path:     expected.Path,
		SHA256:   expected.SHA256,
		Version:  "1",
		Protocol: codex.Protocol,
		Handoff: codex.Witness{
			BaseSchemaSHA256: "base",
			SchemaSHA256:     "schema",
		},
		Interrupt: interruptProof,
	}
}

// reachable is a world whose programs prove an interrupt.
func reachable() *world {
	w := newWorld()
	w.selected = func(_ context.Context, expected codex.Expected) (codex.Probed, error) {
		return program(expected), nil
	}
	return w
}

// reach asks in the background and returns once the caller waits.
func reach(t *testing.T, ctx context.Context, agents *agentcap.Capability) <-chan found {
	t.Helper()
	caller := waiter{ctx, make(chan struct{})}
	answered := make(chan found, 1)
	go func() {
		result, err := agents.Reach(caller, stored())
		answered <- found{result, err}
	}()
	await(t, caller.waiting)
	return answered
}

func TestReachProvesTheManagedProgramAndAsksNoPublication(t *testing.T) {
	w := reachable()
	// Nothing is approved and there is no publication to say so.
	w.factsErr, w.facts = domain.ErrUnavailable, publication.AgentFacts{}
	// The capability itself answers the port, and fills in nothing else.
	var port capabilityport.AgentReach = w.capability(t)
	got, err := port.Reach(context.Background(), stored())
	if err != nil || got.Program.Path != served.Path || got.Program.SHA256 != served.SHA256 || got.Program.Interrupt != interruptProof {
		t.Fatal(got, err)
	}
	if got != (publication.Candidate{
		Binding: stored(),
		Program: got.Program,
		Socket:  w.server.Socket,
		Server:  w.server.ServerIdentity,
	}) {
		t.Fatal(got)
	}
	want := clientport.CodexHost{
		Executable: saved.Path,
		SHA256:     saved.SHA256,
		Socket:     codex.ControlSocket(home),
		Home:       home,
	}
	if w.factsRead != 0 || !slices.Equal(w.calls, []string{"stopping ", "find", "stopping " + served.Path}) || len(w.asked) != 1 || w.asked[0] != want || w.budget != 12*time.Second {
		t.Fatal(w.factsRead, w.calls, w.asked, w.budget)
	}
}

func TestReachWithoutAServerIsRefusedAndStartsNothing(t *testing.T) {
	w := reachable()
	w.find = func(context.Context) (bool, error) {
		return false, nil
	}
	got, err := w.capability(t).Reach(context.Background(), stored())
	if got != (publication.Candidate{}) || !unavailable(err) || w.count("ensure") != 0 || w.count("stopping "+served.Path) != 0 {
		t.Fatal(got, err, w.calls)
	}
}

func TestReachRefusesAProgramWithoutTheInterruptProof(t *testing.T) {
	for code, change := range map[string]func(*codex.Probed){
		codex.InterruptLacking: func(p *codex.Probed) { p.Interrupt = codex.Witness{Code: codex.InterruptLacking} },
		codex.Incompatible:     func(p *codex.Probed) { p.Handoff = codex.Witness{} },
	} {
		w := newWorld()
		w.selected = func(_ context.Context, expected codex.Expected) (codex.Probed, error) {
			out := program(expected)
			change(&out)
			return out, nil
		}
		got, err := w.capability(t).Reach(context.Background(), stored())
		var failure *domain.CodexFailure
		if got != (publication.Candidate{}) || !errors.As(err, &failure) || failure.Code != code {
			t.Error(code, got, err)
		}
	}
}

func TestReachRefusesAForeignBindingAndLooksForNothing(t *testing.T) {
	for name, change := range map[string]func(*task.Binding){
		"invalid":  func(b *task.Binding) { b.Model = "" },
		"provider": func(b *task.Binding) { b.Provider = task.Claude },
		"profile":  func(b *task.Binding) { b.ProfileID = "other" },
		"host":     func(b *task.Binding) { b.HostID = "other" },
	} {
		w := reachable()
		binding := stored()
		change(&binding)
		got, err := w.capability(t).Reach(context.Background(), binding)
		if got != (publication.Candidate{}) || !errors.Is(err, domain.ErrIdentity) || len(w.calls) != 0 {
			t.Error(name, err, w.calls)
		}
	}
}

func TestCloseEndsAReachAndWaitsForIt(t *testing.T) {
	w := reachable()
	entered, ended, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	w.find = func(ctx context.Context) (bool, error) {
		close(entered)
		<-ctx.Done()
		close(ended)
		<-release
		return false, ctx.Err()
	}
	agents := w.capability(t)
	first := reach(t, context.Background(), agents)
	await(t, entered)
	closed := make(chan error, 1)
	go func() {
		closed <- agents.Close(context.Background())
	}()
	await(t, ended)
	select {
	case <-closed:
		t.Fatal("closed beside a reach")
	case <-time.After(20 * time.Millisecond):
	}
	// A caller that stops waiting for it is told that it may still run.
	gone, stop := context.WithCancel(context.Background())
	stop()
	if err := agents.Close(gone); err != domain.ErrUnknown {
		t.Fatal(err)
	}
	close(release)
	if err := await(t, closed); err != nil {
		t.Fatal(err)
	}
	if got := await(t, first); !errors.Is(got.err, domain.ErrUnavailable) {
		t.Fatal(got.err)
	}
	if _, err := agents.Reach(context.Background(), stored()); !errors.Is(err, domain.ErrUnavailable) || w.count("find") != 1 {
		t.Fatal(err, w.calls)
	}
}

func TestCallersAtOnceShareOneReachWhichOneThatLeavesDoesNotEnd(t *testing.T) {
	w := reachable()
	entered, release := w.looking(true, nil)
	agents := w.capability(t)
	ctx, leave := context.WithCancel(context.Background())
	first := reach(t, ctx, agents)
	await(t, entered)
	leave()
	if got := await(t, first); !errors.Is(got.err, domain.ErrUnavailable) {
		t.Fatal(got.err)
	}
	second := reach(t, context.Background(), agents)
	close(release)
	if got := await(t, second); got.err != nil || got.result.Socket != w.server.Socket || w.count("find") != 1 {
		t.Fatal(got, w.calls)
	}
	// A caller that had left before begins nothing.
	if _, err := agents.Reach(ctx, stored()); !errors.Is(err, domain.ErrUnavailable) || w.count("find") != 1 {
		t.Fatal(err, w.calls)
	}
}

func TestTheBudgetCutsAReach(t *testing.T) {
	w := reachable()
	entered := make(chan struct{})
	w.find = func(ctx context.Context) (bool, error) {
		close(entered)
		<-ctx.Done()
		return false, ctx.Err()
	}
	first := reach(t, context.Background(), w.capability(t))
	await(t, entered)
	w.mu.Lock()
	expire := w.expired
	w.mu.Unlock()
	expire()
	if got := await(t, first); !errors.Is(got.err, domain.ErrUnavailable) {
		t.Fatal(got.err)
	}
}

func TestAReachDoesNotJoinAPreparation(t *testing.T) {
	w := reachable()
	entered, release := w.held()
	agents := w.capability(t)
	first := ask(t, context.Background(), agents)
	await(t, entered)
	if got := await(t, reach(t, context.Background(), agents)); got.err != nil || w.count("find") != 1 {
		t.Fatal(got.err, w.calls)
	}
	close(release)
	if got := await(t, first); got.err != nil {
		t.Fatal(got.err)
	}
}

func TestAPreparationDoesNotJoinAReach(t *testing.T) {
	w := reachable()
	entered, release := w.looking(true, nil)
	agents := w.capability(t)
	first := reach(t, context.Background(), agents)
	await(t, entered)
	if got := await(t, ask(t, context.Background(), agents)); got.err != nil || w.count("ensure") != 1 {
		t.Fatal(got.err, w.calls)
	}
	close(release)
	if got := await(t, first); got.err != nil {
		t.Fatal(got.err)
	}
}
