package agent_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	agentcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/agent"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/source"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

const (
	home    = "/home/.codex"
	managed = home + "/packages/app-server-daemon/codex"
)

var (
	saved = codex.Expected{
		Path:   "/apps/codex",
		SHA256: "asking",
	}
	served = codex.Expected{
		Path:   managed,
		SHA256: "managed",
	}
)

// world is every port of the capability. No field is changed without the mutex once
// a call is under way.
type world struct {
	mu       sync.Mutex
	facts    publication.AgentFacts
	factsErr error
	calls    []string
	// selected, ensure, find and same are run inside the port of that name.
	selected func(context.Context, codex.Expected) (codex.Probed, error)
	ensure   func(context.Context) error
	same     func() error
	// find answers whether a server runs; without it one does.
	find func(context.Context) (bool, error)
	// root changes what is measured of a folder.
	root      func(task.Root) task.Root
	factsRead int
	server    codex.Server
	attached  []clientport.CodexHost
	asked     []clientport.CodexHost
	projects  []codex.Project
	listErr   error
	modelErr  error
	closeErr  error
	unfit     map[string]bool
	proven    func(string)
	expired   context.CancelFunc
	budget    time.Duration
}

func newWorld() *world {
	return &world{
		facts: publication.AgentFacts{
			Grant: publication.Grant{
				FullShell:  true,
				Generation: 3,
				ExpiresAt:  time.Unix(99, 0),
				Workspaces: []publication.GrantWorkspace{{WorkspaceID: "work", Root: "/work", Access: "write"}},
			},
			HostGeneration: 5,
			Host:           saved,
			Policy:         []byte("policy"),
		},
		server: codex.Server{
			Socket:        home + "/socket",
			ManagedPath:   managed,
			ManagedDigest: "managed",
			ServerIdentity: codex.ServerIdentity{
				Device: 1,
				Inode:  2,
				Made:   3,
			},
		},
		projects: []codex.Project{{ID: "one", Roots: []string{"/work/repo"}}},
		unfit:    map[string]bool{},
	}
}

func (w *world) called(name string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.calls = append(w.calls, name)
}

func (w *world) count(name string) (n int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, call := range w.calls {
		if call == name {
			n++
		}
	}
	return n
}

func (w *world) change(change func(*publication.AgentFacts)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	change(&w.facts)
}

func (w *world) Facts(context.Context) (publication.AgentFacts, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.factsRead++
	facts := w.facts
	facts.Policy = slices.Clone(facts.Policy)
	facts.Grant.Workspaces = slices.Clone(facts.Grant.Workspaces)
	return facts, w.factsErr
}

func (w *world) Select(ctx context.Context, expected codex.Expected) (codex.Probed, error) {
	w.called("select " + expected.Path)
	if w.selected != nil {
		return w.selected(ctx, expected)
	}
	return codex.Probed{
		Path:   expected.Path,
		SHA256: expected.SHA256,
	}, nil
}

func (w *world) Stopping(ctx context.Context, expected codex.Expected) (codex.Probed, error) {
	w.called("stopping " + expected.Path)
	if w.selected != nil {
		return w.selected(ctx, expected)
	}
	return codex.Probed{
		Path:   expected.Path,
		SHA256: expected.SHA256,
	}, nil
}

func (w *world) Ensure(ctx context.Context, host clientport.CodexHost) (codex.Server, error) {
	w.called("ensure")
	w.mu.Lock()
	w.asked = append(w.asked, host)
	w.mu.Unlock()
	if w.ensure != nil {
		if err := w.ensure(ctx); err != nil {
			return codex.Server{}, err
		}
	}
	return w.server, nil
}

func (w *world) Find(ctx context.Context, host clientport.CodexHost) (*codex.Server, error) {
	w.called("find")
	w.mu.Lock()
	w.asked = append(w.asked, host)
	w.mu.Unlock()
	found, err := true, error(nil)
	if w.find != nil {
		found, err = w.find(ctx)
	}
	if !found || err != nil {
		return nil, err
	}
	server := w.server
	return &server, nil
}

func (w *world) Attach(_ context.Context, host clientport.CodexHost) (clientport.CodexConnection, error) {
	w.called("attach")
	w.attached = append(w.attached, host)
	return w, nil
}

func (w *world) Projects(context.Context) ([]codex.Project, error)    { return w.projects, w.listErr }
func (w *world) Models(context.Context) ([]codex.RuntimeModel, error) { return nil, nil }

func (w *world) Same(context.Context) error {
	w.called("same")
	if w.same != nil {
		return w.same()
	}
	return nil
}

func (w *world) Close() error {
	w.called("close")
	return w.closeErr
}

func (w *world) Repository(_ context.Context, path string) (task.Root, error) {
	w.called("repository")
	if w.proven != nil {
		w.proven(path)
	}
	if w.unfit[path] {
		return task.Root{}, domain.ErrAgentProject
	}
	root := task.Root{
		Path:               path,
		Device:             "1",
		Inode:              "2",
		GitCommonDirectory: path + "/.git",
	}
	if w.root != nil {
		root = w.root(root)
	}
	return root, nil
}

type models struct {
	world *world
}

func (m models) Effective(_ context.Context, input capabilityport.EffectiveParams) (source.Selection, error) {
	config := input.Config

	m.world.called("model " + string(config))
	effort := "high"
	return source.Selection{
		Harness:      "codex",
		ModelAlias:   "default",
		Model:        "model",
		Effort:       &effort,
		ConfigSHA256: "digest",
	}, m.world.modelErr
}

func (w *world) dependencies() agentcap.Deps {
	return agentcap.Deps{
		Publication: w,
		Hosts:       w,
		Daemon:      w,
		Connections: w,
		Folders:     w,
		Models:      models{w},
		ProfileID:   "profile",
		HostID:      "host",
		Home:        home,
		// The test says when the time of a preparation is over.
		Deadlines: capabilityTimeout(func(parent context.Context, budget time.Duration) (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(parent)
			w.mu.Lock()
			defer w.mu.Unlock()
			w.budget, w.expired = budget, cancel
			return ctx, cancel
		}),
	}
}

func (w *world) capability(t *testing.T) *agentcap.Capability {
	t.Helper()
	return agentcap.New(context.Background(), w.dependencies())
}

func TestMissingDependenciesRefuseEveryRequestAndRunNothing(t *testing.T) {
	w := newWorld()
	w.capability(t)
	for name, drop := range map[string]func(*agentcap.Deps){
		"publication": func(d *agentcap.Deps) { d.Publication = nil },
		"hosts":       func(d *agentcap.Deps) { d.Hosts = nil },
		"daemon":      func(d *agentcap.Deps) { d.Daemon = nil },
		"connections": func(d *agentcap.Deps) { d.Connections = nil },
		"folders":     func(d *agentcap.Deps) { d.Folders = nil },
		"models":      func(d *agentcap.Deps) { d.Models = nil },
		"profile":     func(d *agentcap.Deps) { d.ProfileID = "" },
		"host":        func(d *agentcap.Deps) { d.HostID = "" },
		"home":        func(d *agentcap.Deps) { d.Home = "" },
		"timeout":     func(d *agentcap.Deps) { d.Deadlines = nil },
	} {
		d := w.dependencies()
		drop(&d)
		agents := agentcap.New(context.Background(), d)
		ctx := context.Background()
		_, prepared := agents.Prepare(ctx)
		_, projects := agents.Projects(ctx)
		_, storedErr := agents.Stored(ctx, capabilityport.StoredParams{
			Binding: stored(),
			Begin:   true,
		})
		_, reachErr := agents.Reach(ctx, stored())
		for _, err := range []error{prepared, projects, storedErr, reachErr} {
			if !errors.Is(err, domain.ErrUnavailable) {
				t.Error(name, err)
			}
		}
		if err := agents.Close(ctx); err != nil {
			t.Error(name, err)
		}
	}
	agents := agentcap.New(nil, w.dependencies()) //nolint:staticcheck
	if _, err := agents.Prepare(context.Background()); !errors.Is(err, domain.ErrUnavailable) {
		t.Error("lifetime", err)
	}
	if len(w.calls) != 0 {
		t.Fatal(w.calls)
	}
}

func TestFactsThatRefuseTouchNoHost(t *testing.T) {
	broken := errors.New("publication in doubt")
	for name, c := range map[string]struct {
		change func(*world)
		want   error
	}{
		"journal only": {func(w *world) { w.facts.Grant.JournalOnly = true }, domain.ErrFullAccess},
		"commands":     {func(w *world) { w.facts.Grant.FullShell = false }, domain.ErrFullAccess},
		"exclusion":    {func(w *world) { w.facts.Grant.Excluded = []string{"work"} }, domain.ErrAgentWorkspace},
		"no folder": {func(w *world) {
			w.facts = publication.AgentFacts{Grant: publication.Grant{
				FullShell:  true,
				Generation: 1,
			}}
		}, domain.ErrAgentWorkspace},
		"unread": {func(w *world) { w.factsErr = broken }, broken},
	} {
		w := newWorld()
		c.change(w)
		agents := w.capability(t)
		_, prepared := agents.Prepare(context.Background())
		_, listed := agents.Projects(context.Background())
		if !errors.Is(prepared, c.want) || !errors.Is(listed, c.want) || prepared.Error() != c.want.Error() || len(w.calls) != 0 {
			t.Error(name, prepared, listed, w.calls)
		}
	}
}

type capabilityTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)

func (f capabilityTimeout) WithTimeout(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	return f(ctx, limit)
}

func (capabilityTimeout) WithDeadline(ctx context.Context, end time.Time) (context.Context, context.CancelFunc) {
	return context.WithDeadline(ctx, end)
}
