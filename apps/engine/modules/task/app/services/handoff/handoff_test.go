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

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	tasksvc "github.com/legrch/farol/apps/engine/modules/task/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/id"
	"github.com/legrch/farol/apps/engine/modules/task/infra/intent"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	"golang.org/x/sys/unix"
)

const head = "0123456789012345678901234567890123456789"

type selection struct {
	binding  task.Binding
	approval string
}

func (s selection) Binding() task.Binding { return s.binding }
func (s selection) Follows() bool         { return true }

// codex is one server that outlives the clients and the engine.
type codex struct {
	mu         sync.Mutex
	dispatched []task.Intent
	turns      map[string]clientport.Observation
	// sinks take what a running turn reports after its dispatch has answered.
	sinks map[string]func() error
	// lost starts the turn and loses the answer; down answers no observation.
	lost, down bool
}

type codexClient struct {
	*codex
	binding  task.Binding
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

// DispatchObserved is what the Task service calls on the real client too. A turn
// that cannot deliver its events costs the client its connection.
func (c *codexClient) DispatchObserved(ctx context.Context, d clientport.Dispatch, record func(task.Reference) error, event func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	receipt, err := c.Dispatch(ctx, d, record)
	if err == nil && receipt.State == task.Known {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.sinks[d.Intent.OperationID] = func() error {
			if c.closed.Load() {
				return nil
			}
			err := event(context.Background(), task.ExecutionEvent{RunID: d.Intent.TaskID, DispatchID: d.Intent.OperationID, EventID: "event", StreamID: "stream", Generation: 1, SourceSequence: 1,
				TimestampMillis: 1, Kind: task.ToolStarted, Source: task.RuntimeEvidence, Reference: receipt.Reference, ItemID: "item"})
			if err != nil {
				c.closed.Store(true)
			}
			return err
		}
	}
	return receipt, err
}
func (c *codexClient) Observe(_ context.Context, binding task.Binding, at task.Reference) (clientport.Observation, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if binding != c.binding || !at.Complete(task.Codex) {
		return clientport.Observation{}, task.ErrIdentity
	}
	if c.down || c.closed.Load() {
		return clientport.Observation{}, task.ErrUnknown
	}
	return c.turns[at.TurnID], nil
}
func (c *codex) sent() int { c.mu.Lock(); defer c.mu.Unlock(); return len(c.dispatched) }

// report delivers the first event of a running turn, once.
func (c *codex) report(t *testing.T, operation string) {
	t.Helper()
	c.mu.Lock()
	sink := c.sinks[operation]
	delete(c.sinks, operation)
	c.mu.Unlock()
	if sink == nil {
		return
	}
	if err := sink(); err != nil {
		t.Fatal("the running turn lost its connection", err)
	}
}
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
	// onHead runs while a create reads the revision, after it found the folder idle.
	onHead  func()
	clients []*codexClient
}

func (e *engine) Current(context.Context) (*capability.HandoffGrant, error) {
	if e.published != nil {
		return nil, e.published
	}
	grant := e.grant
	grant.Authority = approval{e, grant.Selection}
	return &grant, nil
}
func (e *engine) Head(context.Context, task.Root) (string, error) {
	if e.onHead != nil {
		e.onHead()
	}
	return e.head, nil
}
func (e *engine) Now() time.Time { return time.Unix(1000, 0) }
func (e *engine) Open(selected clientport.ProfileSelection, _ func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (clientport.ProfileClient, error) {
	client := &codexClient{codex: e.codex, binding: selected.Binding(), dispatch: dispatch}
	e.clients = append(e.clients, client)
	return client, nil
}

// approval is the authority of one read of the publication. It holds while that
// is still the one published, and for its exact binding.
type approval struct {
	e        *engine
	selected clientport.ProfileSelection
}

func (a approval) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return a.selected.Binding(), nil
}
func (a approval) Recheck(_ context.Context, binding task.Binding) error {
	if a.selected != a.e.grant.Selection || binding != a.selected.Binding() {
		return task.ErrIdentity
	}
	return a.e.recheck
}

// adapter is what composition builds over the Task service.
type adapter struct {
	*tasksvc.Service
	client *codexClient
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
	e := &engine{t: t, root: taskrepo.FilesystemRoot{ProfileID: "profile", Path: path, Device: uint64(st.Dev), Inode: uint64(st.Ino)}, codex: &codex{turns: map[string]clientport.Observation{}, sinks: map[string]func() error{}}}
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
	e.codex.report(e.t, operation)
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
