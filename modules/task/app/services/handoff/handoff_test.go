package handoff

// The journal, the profile lifetime and the Task service are the real ones. The
// Codex client, the publication and the revision reader are scripted, so nothing
// here says anything about a real Codex.
import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/modules/task/app/ports/client"
	"github.com/legrch/farol/modules/task/app/ports/peer"
	"github.com/legrch/farol/modules/task/app/ports/repo"
	"github.com/legrch/farol/modules/task/app/services/profile"
	tasksvc "github.com/legrch/farol/modules/task/app/services/task"
	"github.com/legrch/farol/modules/task/domain/task"
	providerclient "github.com/legrch/farol/modules/task/infra/clients/provider"
	"github.com/legrch/farol/modules/task/infra/id"
	"github.com/legrch/farol/modules/task/infra/intent"
	taskrepo "github.com/legrch/farol/modules/task/infra/repos/task"
	"golang.org/x/sys/unix"
)

const head = "0123456789012345678901234567890123456789"

type selection struct {
	binding task.Binding
}

func (s selection) Binding() task.Binding { return s.binding }
func (s selection) Follows() bool         { return true }

// codex is one server that outlives the clients and the engine.
type codex struct {
	mu         sync.Mutex
	dispatched []task.Intent
	turns      map[string]clientport.Observation
	// lost starts the turn and loses the answer; down answers no observation.
	lost, down bool
}

type codexClient struct {
	*codex
	dispatch func(context.Context, task.Intent) error
	closed   atomic.Bool
}

func (c *codexClient) Close(context.Context) error { c.closed.Store(true); return nil }
func (c *codexClient) Supports(context.Context, task.Binding) (task.Capabilities, error) {
	return task.Capabilities{Create: true, Continue: true, Message: true, Cancel: true}, nil
}
func (c *codexClient) Dispatch(ctx context.Context, d clientport.Dispatch, record func(task.Reference) error) (task.Receipt, error) {
	if err := c.dispatch(ctx, d.Intent); err != nil {
		return task.Receipt{}, err
	}
	c.mu.Lock()
	c.dispatched = append(c.dispatched, d.Intent)
	at := task.Reference{ThreadID: "thread-" + d.Intent.TaskID, TurnID: "turn-" + d.Intent.OperationID}
	c.turns[at.TurnID] = clientport.Observation{Reference: at, Lifecycle: task.Running}
	lost := c.lost
	c.mu.Unlock()
	if lost {
		return task.Receipt{}, task.ErrUnknown
	}
	return task.Receipt{State: task.Known, Reference: at, Lifecycle: task.Running}, record(at)
}
func (c *codexClient) Observe(_ context.Context, _ task.Binding, at task.Reference) (clientport.Observation, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.down || c.closed.Load() {
		return clientport.Observation{}, task.ErrUnknown
	}
	return c.turns[at.TurnID], nil
}
func (c *codex) sent() int { c.mu.Lock(); defer c.mu.Unlock(); return len(c.dispatched) }
func (c *codex) end(operation string, as task.Lifecycle, text string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	turn := c.turns["turn-"+operation]
	turn.Lifecycle, turn.Result = as, text
	c.turns["turn-"+operation] = turn
}

// engine is one run over a journal that outlives it.
type engine struct {
	*Service
	t         *testing.T
	root      taskrepo.FilesystemRoot
	store     *taskrepo.Filesystem
	lifetime  *profile.Service
	codex     *codex
	grant     capability.HandoffGrant
	published error
	recheck   error
	head      string
	clients   []*codexClient
}

func (e *engine) Current(context.Context) (*capability.HandoffGrant, error) {
	if e.published != nil {
		return nil, e.published
	}
	grant := e.grant
	return &grant, nil
}
func (e *engine) Head(context.Context, task.Root) (string, error) { return e.head, nil }
func (e *engine) Now() time.Time                                  { return time.Unix(1000, 0) }
func (e *engine) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return e.grant.Selection.Binding(), nil
}
func (e *engine) Recheck(context.Context, task.Binding) error { return e.recheck }
func (e *engine) Open(_ clientport.ProfileSelection, _ func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (clientport.ProfileClient, error) {
	client := &codexClient{codex: e.codex, dispatch: dispatch}
	e.clients = append(e.clients, client)
	return client, nil
}

// adapter is what composition builds over the Task service.
type adapter struct {
	*tasksvc.Service
	client *codexClient
}

func (a adapter) Status(ctx context.Context, taskID string) error {
	_, err := a.Service.Status(ctx, tasksvc.StatusQuery{TaskID: taskID})
	return err
}
func (a adapter) Observe(ctx context.Context, binding task.Binding, at task.Reference) (clientport.Observation, error) {
	return a.client.Observe(ctx, binding, at)
}
func (a adapter) Apply(ctx context.Context, e capability.HandoffEffect) (task.Receipt, error) {
	if e.Action != task.Create {
		return task.Receipt{}, task.ErrUnsupported
	}
	out, err := a.Create(ctx, tasksvc.CreateCommand{OperationID: e.OperationID, TaskID: e.TaskID, Message: e.Message, Selection: e.Selection})
	if err != nil {
		return task.Receipt{}, err
	}
	return out.Receipt, nil
}

func build(route repo.SelectedJournal, over clientport.ProfileClient, authority peer.Authority, effects bool) (capability.HandoffTurn, error) {
	client := over.(*codexClient)
	providers := map[task.Provider]clientport.Provider{task.Codex: client}
	if effects {
		s, err := tasksvc.NewOwned(route, authority, providers, nil, intent.Fingerprint, providerclient.NewProgress)
		return adapter{s, client}, err
	}
	s, err := tasksvc.New(route, authority, providers, nil, intent.Fingerprint, providerclient.NewProgress)
	return adapter{s, client}, err
}

func grant() capability.HandoffGrant {
	root := task.Root{Path: "/fixture/project", Device: "1", Inode: "2", GitCommonDirectory: "/fixture/project/.git"}
	return capability.HandoffGrant{
		Origin:    clientport.ProfileOrigin{ProfileID: "profile", BackendGeneration: "generation", OwnerID: "owner"},
		Selection: selection{binding: task.Binding{Provider: task.Codex, ProfileID: "profile", HostID: "host", ProjectID: "project", WorkspaceID: "workspace", Project: root, Writer: root, ModelAlias: "alias", Model: "model", Effort: "high", ConfigDigest: strings.Repeat("a", 64)}},
		Sandbox:   "workspace-write", ApprovalPolicy: "on-request", ExpiresAt: time.Unix(2000, 0), See: true, Control: true,
		Capabilities: task.Capabilities{Create: true, Continue: true, Message: true, Cancel: true},
	}
}

func start(t *testing.T) *engine {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(path, "journal")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		t.Fatal(err)
	}
	e := &engine{t: t, root: taskrepo.FilesystemRoot{ProfileID: "profile", Path: path, Device: uint64(st.Dev), Inode: uint64(st.Ino)}, codex: &codex{turns: map[string]clientport.Observation{}}}
	return e.run(grant())
}

// run starts a lifetime over the same journal and the same Codex.
func (e *engine) run(g capability.HandoffGrant) *engine {
	e.t.Helper()
	store, err := taskrepo.OpenFilesystem(e.root)
	if err != nil {
		e.t.Fatal(err)
	}
	next := &engine{t: e.t, root: e.root, store: store, codex: e.codex, grant: g, head: head}
	next.grant.Authority = next
	journal := &taskrepo.Profile{Journal: store, Retire: store.Close}
	next.lifetime = profile.New(profile.Dependencies{OwnerID: g.Origin.OwnerID, ProfileID: g.Origin.ProfileID, BackendGeneration: g.Origin.BackendGeneration,
		Bound: func() bool { return true }, Journal: journal, Clients: next, Gate: &sync.Mutex{}, Closed: &atomic.Bool{}, Missing: func(v any) bool { return v == nil }})
	served, err := profile.NewHandoff(next.lifetime, build)
	if err != nil {
		e.t.Fatal(err)
	}
	if next.Service, err = New(Dependencies{Origin: g.Origin, Journal: journal, Lifetime: served, Grants: next, Revisions: next, IDs: id.Random{}, Clock: next}); err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(next.stop)
	return next
}
func (e *engine) stop() {
	if _, err := e.lifetime.Close(context.Background(), profile.CloseCommand{}); err != nil {
		e.t.Error(err)
	}
}
func (e *engine) restart() *engine { e.t.Helper(); e.stop(); return e.run(e.grant) }

func (e *engine) bytes() []byte {
	e.t.Helper()
	stored, err := os.ReadFile(filepath.Join(e.root.Path, "journal.json"))
	if err != nil {
		e.t.Fatal(err)
	}
	return bytes.Clone(stored)
}

func allowed(context.Context) error { return nil }

func creating(operation string) CreateCommand {
	return CreateCommand{Caller: allowed, OperationID: operation, ProjectID: "project", ExpectedRevision: head, Message: "do the work"}
}
func (e *engine) created(operation string) string {
	e.t.Helper()
	out, err := e.Create(context.Background(), creating(operation))
	if err != nil || !out.Accepted || out.Receipt.State != task.Known || out.DispatchID != operation {
		e.t.Fatal("create", out, err)
	}
	return out.TaskID
}
func (e *engine) status(taskID string) *StatusResult {
	e.t.Helper()
	out, err := e.Status(context.Background(), StatusQuery{Caller: allowed, TaskID: taskID})
	if err != nil {
		e.t.Fatal("status", err)
	}
	return out
}
func (e *engine) rows() []Row {
	e.t.Helper()
	out, err := e.List(context.Background(), ListQuery{Caller: allowed})
	if err != nil {
		e.t.Fatal("list", err)
	}
	return out.Rows
}
