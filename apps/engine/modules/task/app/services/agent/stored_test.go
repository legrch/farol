package agent_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/services/agent"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// stored is the binding of a task in the world's project, as a journal row keeps
// it: the device and inode are those of an earlier boot.
func stored() task.Binding {
	root := task.Root{Path: "/work/repo", Device: "9", Inode: "8", GitCommonDirectory: "/work/repo/.git"}
	return task.Binding{Provider: task.Codex, ProfileID: "profile", HostID: "host", ProjectID: "one", WorkspaceID: "work",
		Project: root, Writer: root, ModelAlias: "default", Model: "model", Effort: "high", ConfigDigest: "digest"}
}

type found struct {
	result *agent.StoredResult
	err    error
}

// joiner closes joined once the service first waits on the caller's context. A
// caller that asks again waits on it again.
type joiner struct {
	context.Context
	once   *sync.Once
	joined chan struct{}
}

func (j joiner) Done() <-chan struct{} {
	j.once.Do(func() { close(j.joined) })
	return j.Context.Done()
}

// join reads a stored binding in the background and returns once the caller waits.
func join(t *testing.T, service *agent.Service, begin bool) <-chan found {
	t.Helper()
	caller := joiner{context.Background(), &sync.Once{}, make(chan struct{})}
	answered := make(chan found, 1)
	go func() {
		result, err := service.Stored(caller, agent.StoredQuery{Binding: stored(), Begin: begin})
		answered <- found{result, err}
	}()
	await(t, caller.joined)
	return answered
}

// looking keeps the first Find until it is released, and then answers it.
func (w *world) looking(runs bool, err error) (entered, release chan struct{}) {
	entered, release = make(chan struct{}, 4), make(chan struct{})
	w.find = func(context.Context) (bool, error) {
		entered <- struct{}{}
		<-release
		return runs, err
	}
	return entered, release
}

func unavailable(err error) bool {
	var failure *codex.Failure
	return errors.As(err, &failure) && failure.Code == codex.DaemonUnavailable
}

func TestStoredProvesTheBindingAnewAndAsksCodexForNoList(t *testing.T) {
	for _, begin := range []bool{false, true} {
		w := newWorld()
		// The model and the project are gone from the lists.
		w.modelErr, w.listErr, w.projects = task.ErrAgentModel, task.ErrUnavailable, nil
		got, err := w.service(t).Stored(context.Background(), agent.StoredQuery{Binding: stored(), Begin: begin})
		if err != nil {
			t.Fatal(err)
		}
		fresh := stored()
		fresh.Project.Device, fresh.Project.Inode = "1", "2"
		fresh.Writer = fresh.Project
		candidate := got.Candidate
		if candidate.Binding != fresh || candidate.Program.Path != served.Path || candidate.Program.SHA256 != served.SHA256 ||
			candidate.Socket != w.server.Socket || candidate.Server != w.server.ServerIdentity || candidate.HostGeneration != 5 || candidate.ComputerGeneration != 3 ||
			!candidate.ExpiresAt.Equal(time.Unix(99, 0)) {
			t.Fatal(candidate)
		}
		asks := map[bool]string{false: "find", true: "ensure"}[begin]
		if want := []string{"repository", "select " + saved.Path, asks, "select " + served.Path}; !slices.Equal(w.calls, want) {
			t.Fatal(w.calls)
		}
	}
}

func TestStoredRefusesAnotherBindingAndReadsNothing(t *testing.T) {
	for name, change := range map[string]func(*task.Binding){
		"invalid":        func(b *task.Binding) { b.Model = "" },
		"provider":       func(b *task.Binding) { b.Provider = task.Claude },
		"profile":        func(b *task.Binding) { b.ProfileID = "other" },
		"host":           func(b *task.Binding) { b.HostID = "other" },
		"another writer": func(b *task.Binding) { b.Writer.Path = "/work/other" },
	} {
		w := newWorld()
		binding := stored()
		change(&binding)
		got, err := w.service(t).Stored(context.Background(), agent.StoredQuery{Binding: binding, Begin: true})
		if got != nil || !errors.Is(err, task.ErrIdentity) || w.factsRead != 0 || len(w.calls) != 0 {
			t.Error(name, err, w.factsRead, w.calls)
		}
	}
}

func TestStoredRefusesWhatIsNotApprovedBeforeAnyProcess(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*publication.AgentFacts)
		want   error
	}{
		"commands":          {func(f *publication.AgentFacts) { f.Grant.FullShell = false }, task.ErrFullAccess},
		"journal only":      {func(f *publication.AgentFacts) { f.Grant.JournalOnly = true }, task.ErrUnavailable},
		"another folder":    {func(f *publication.AgentFacts) { f.Grant.Workspaces[0].Root = "/elsewhere" }, task.ErrAgentWorkspace},
		"read access alone": {func(f *publication.AgentFacts) { f.Grant.Workspaces[0].Access = "read" }, task.ErrAgentWorkspace},
		"another workspace": {func(f *publication.AgentFacts) { f.Grant.Workspaces[0].WorkspaceID = "other" }, task.ErrIdentity},
	} {
		w := newWorld()
		c.change(&w.facts)
		got, err := w.service(t).Stored(context.Background(), agent.StoredQuery{Binding: stored(), Begin: true})
		if got != nil || !errors.Is(err, c.want) || len(w.calls) != 0 {
			t.Error(name, err, w.calls)
		}
	}
}

func TestStoredRefusesAFolderThatIsNotTheBoundOneAndStartsNothing(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*world)
		want   error
	}{
		"refused": {func(w *world) { w.unfit["/work/repo"] = true }, task.ErrAgentProject},
		"another common directory": {func(w *world) {
			w.root = func(r task.Root) task.Root { r.GitCommonDirectory = "/work/other/.git"; return r }
		}, task.ErrIdentity},
		"another path": {func(w *world) {
			w.root = func(r task.Root) task.Root { r.Path = "/work/other"; return r }
		}, task.ErrIdentity},
	} {
		w := newWorld()
		c.change(w)
		got, err := w.service(t).Stored(context.Background(), agent.StoredQuery{Binding: stored(), Begin: true})
		if got != nil || !errors.Is(err, c.want) || !slices.Equal(w.calls, []string{"repository"}) {
			t.Error(name, err, w.calls)
		}
	}
}

func TestStoredAnswersTheEndOfTheCallerWhileItsFolderIsMeasured(t *testing.T) {
	w := newWorld()
	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	w.unfit["/work/repo"] = true
	w.proven = func(string) { leave() }
	_, err := w.service(t).Stored(ctx, agent.StoredQuery{Binding: stored(), Begin: true})
	if !errors.Is(err, context.Canceled) || !slices.Equal(w.calls, []string{"repository"}) {
		t.Fatal(err, w.calls)
	}
}

func TestStoredWithoutBeginStartsNoServer(t *testing.T) {
	broken := &codex.Failure{Code: codex.DaemonStartUnknown}
	for name, c := range map[string]struct {
		err  error
		want func(error) bool
	}{
		"no server":            {nil, unavailable},
		"an inconclusive look": {broken, func(err error) bool { return errors.Is(err, broken) }},
	} {
		w := newWorld()
		w.find = func(context.Context) (bool, error) { return false, c.err }
		got, err := w.service(t).Stored(context.Background(), agent.StoredQuery{Binding: stored()})
		if got != nil || !c.want(err) || w.count("find") != 1 || w.count("ensure") != 0 || w.count("select "+served.Path) != 0 {
			t.Error(name, err, w.calls)
		}
	}
}

func TestStoredRefusesFactsThatMovedWhileItPrepared(t *testing.T) {
	for name, change := range map[string]func(*publication.AgentFacts){
		"approval":        func(f *publication.AgentFacts) { f.Grant.Generation++ },
		"host generation": func(f *publication.AgentFacts) { f.HostGeneration++ },
		"commands":        func(f *publication.AgentFacts) { f.Grant.FullShell = false },
	} {
		w := newWorld()
		// The last proof of the preparation reads no facts after it.
		w.selected = func(_ context.Context, expected codex.Expected) (codex.Probed, error) {
			if expected == served {
				w.change(change)
			}
			return codex.Probed{Path: expected.Path, SHA256: expected.SHA256}, nil
		}
		got, err := w.service(t).Stored(context.Background(), agent.StoredQuery{Binding: stored(), Begin: true})
		if got != nil || !errors.Is(err, task.ErrUnavailable) || w.count("select "+served.Path) != 1 {
			t.Error(name, err, w.calls)
		}
	}
}

func TestACallerThatMayNotStartSharesAStartingPreparation(t *testing.T) {
	w := newWorld()
	entered, release := w.held()
	service := w.service(t)
	first := ask(t, context.Background(), service)
	await(t, entered)
	second := join(t, service, false)
	close(release)
	if got := await(t, first); got.err != nil {
		t.Fatal(got.err)
	}
	if got := await(t, second); got.err != nil || got.result.Candidate.Socket != w.server.Socket {
		t.Fatal(got)
	}
	if w.count("ensure") != 1 || w.count("find") != 0 {
		t.Fatal(w.calls)
	}
}

func TestACallerThatMayStartDoesNotTakeNoServerFromOneThatMayNot(t *testing.T) {
	w := newWorld()
	entered, release := w.looking(false, nil)
	service := w.service(t)
	first := join(t, service, false)
	await(t, entered)
	second := join(t, service, true)
	close(release)
	if got := await(t, first); !unavailable(got.err) {
		t.Fatal(got.err)
	}
	if got := await(t, second); got.err != nil || got.result.Candidate.Socket != w.server.Socket {
		t.Fatal(got)
	}
	if w.count("find") != 1 || w.count("ensure") != 1 {
		t.Fatal(w.calls)
	}
}

func TestACallerThatMayStartTakesAServerOrARefusalFromOneThatMayNot(t *testing.T) {
	broken := &codex.Failure{Code: codex.DaemonStartUnknown}
	for name, c := range map[string]struct {
		runs bool
		err  error
	}{"a server": {true, nil}, "an inconclusive look": {false, broken}} {
		w := newWorld()
		entered, release := w.looking(c.runs, c.err)
		service := w.service(t)
		first := join(t, service, false)
		await(t, entered)
		second := join(t, service, true)
		close(release)
		for _, answered := range []<-chan found{first, second} {
			if got := await(t, answered); !errors.Is(got.err, c.err) || (got.result != nil) != c.runs {
				t.Error(name, got)
			}
		}
		if w.count("find") != 1 || w.count("ensure") != 0 {
			t.Error(name, w.calls)
		}
	}
}

func TestAClosedServiceReadsNoStoredWork(t *testing.T) {
	w := newWorld()
	service := w.service(t)
	if _, err := service.Close(context.Background(), agent.CloseCommand{}); err != nil {
		t.Fatal(err)
	}
	_, err := service.Stored(context.Background(), agent.StoredQuery{Binding: stored(), Begin: true})
	if !errors.Is(err, task.ErrUnavailable) || len(w.calls) != 0 {
		t.Fatal(err, w.calls)
	}
}

func TestAgentWorkAnswersTheStoredUseCase(t *testing.T) {
	w := newWorld()
	port := agent.AgentWork{Agent: w.service(t)}
	got, err := port.Stored(context.Background(), stored(), false)
	if err != nil || got.Binding.ProjectID != "one" || w.count("find") != 1 || w.count("ensure") != 0 {
		t.Fatal(got, err, w.calls)
	}
	if _, err := port.Stored(context.Background(), stored(), true); err != nil || w.count("ensure") != 1 {
		t.Fatal(err, w.calls)
	}
	if got, err := port.Stored(context.Background(), task.Binding{}, true); !errors.Is(err, task.ErrIdentity) || got != (publication.Candidate{}) {
		t.Fatal(got, err)
	}
	if _, err := (agent.AgentWork{}).Stored(context.Background(), stored(), true); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal(err)
	}
}
