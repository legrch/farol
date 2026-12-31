package handoff

// The journal, the profile lifetime and the Task service are the real ones. The
// Codex client, the publication and the revision reader are scripted, so nothing
// here says anything about a real Codex.
import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	tasksvc "github.com/legrch/farol/apps/engine/modules/task/app/services/task"
	codexdomain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	projectdomain "github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/intent"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	"github.com/legrch/farol/pkg/id"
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
	// order has the turns as they started, and messages the ID each opens with.
	order    []string
	messages map[string]string
	// steered has the IDs of the messages each turn took. unnamed is a Codex that
	// keeps none, and unread one whose turn's items cannot be read.
	steered         map[string][]string
	unnamed, unread bool
	// sinks take what a running turn reports after its dispatch has answered.
	sinks map[string]func(task.ExecutionEvent) error
	// lost is where the answer to a write goes missing, empty for nowhere: "start"
	// before the thread is known, "thread" after it was recorded, "turn" once the
	// turn runs or the control was taken, "recorded" after that was recorded too.
	lost string
	// stale names a prior turn acknowledged in place of an unidentifiable launch.
	stale string
	// down answers no read, and costs a client that asks its one connection.
	down, observeFails bool
	// hang holds a read of a turn until its context ends, when set.
	hang chan struct{}
	// seen runs once a turn was read, before anything of it is stored.
	seen func()
	// taken runs once Codex has acknowledged a stop, before its receipt is stored.
	taken func()
	// began runs once Codex runs a turn, before Farol records it.
	began func()
	// reported is what an ended turn says it did, nil when it cannot be read, and
	// asked has the turns that were asked for it. reading runs during such a read.
	reported *task.TurnEvidence
	asked    []task.Reference
	reading  func()
}

type codexClient struct {
	*codex
	binding  task.Binding
	dispatch func(context.Context, task.Intent) error
	closed   atomic.Bool
	// blocked is what the real client becomes after an unknown outcome.
	blocked atomic.Bool
	// severed is a client that lost its one connection.
	severed atomic.Bool
}

func (c *codexClient) Ended() task.Reference       { return task.Reference{} }
func (c *codexClient) Close(context.Context) error { c.closed.Store(true); return nil }
func (c *codexClient) Supports(context.Context, task.Binding) (task.Capabilities, error) {
	if c.blocked.Load() || c.closed.Load() {
		return task.Capabilities{}, task.ErrUnknown
	}
	return task.Capabilities{Create: true, Continue: true, Message: true, Cancel: true}, nil
}

// Dispatch records a thread before it starts a turn in it, and a control only
// once it was taken, as the real one does. It asks before each write, and one that
// it kept back is a refusal.
func (c *codexClient) Dispatch(ctx context.Context, d clientport.Dispatch, record func(task.Reference) error) (task.Receipt, error) {
	kept := func() (task.Receipt, error) {
		c.blocked.Store(true)
		return task.Receipt{State: task.Rejected, Code: task.NotSent}, nil
	}
	if c.dispatch(ctx, d.Intent) != nil {
		return kept()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	i, at := d.Intent, d.Intent.Expected
	if i.Action == task.Cancel && c.turns[at.TurnID].Lifecycle != task.Running {
		return task.Receipt{State: task.Rejected, Code: "CODEX_ACTIVE_TURN_REQUIRED"}, nil
	}
	c.dispatched = append(c.dispatched, i)
	unknown := task.Receipt{State: task.Uncertain}
	c.blocked.Store(c.lost != "")
	if c.lost == "start" {
		return unknown, nil
	}
	if i.Action == task.Message {
		if c.steered == nil {
			c.steered = map[string][]string{}
		}
		c.steered[at.TurnID] = append(c.steered[at.TurnID], i.OperationID)
	}
	if i.Action == task.Create {
		at.ThreadID = "thread-" + i.TaskID
		if err := record(at); err != nil {
			return unknown, err
		}
	}
	if c.lost == "thread" {
		return unknown, nil
	}
	if i.Action == task.Create {
		if c.dispatch(ctx, i) != nil {
			return kept()
		}
	}
	if i.Action == task.Create || i.Action == task.Continue {
		at.TurnID = "turn-" + i.OperationID
		if c.stale != "" {
			c.starts(at, "")
			at.TurnID = c.stale
		} else {
			c.starts(at, i.OperationID)
		}
		if c.began != nil {
			c.began()
		}
	}
	if c.lost == "turn" {
		return unknown, nil
	}
	if err := record(at); err != nil || c.lost == "recorded" {
		return unknown, err
	}
	return task.Receipt{State: task.Known, Reference: at, Lifecycle: task.Running, CancelRequested: i.Action == task.Cancel}, nil
}

// starts adds a running turn. The caller holds the lock.
func (c *codex) starts(at task.Reference, messageID string) {
	c.messages[at.TurnID] = messageID
	c.turns[at.TurnID], c.order = clientport.Observation{Reference: at, Lifecycle: task.Running}, append(c.order, at.TurnID)
}

// DispatchObserved is what the Task service calls on the real client too. A turn
// that cannot deliver its events costs the client its connection.
func (c *codexClient) DispatchObserved(ctx context.Context, d clientport.Dispatch, record func(task.Reference) error, event func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	receipt, err := c.Dispatch(ctx, d, record)
	if err != nil || receipt.State != task.Known {
		return receipt, err
	}
	if i := d.Intent; i.Action == task.Create || i.Action == task.Continue {
		sequence := uint64(0)
		c.mu.Lock()
		c.sinks[i.OperationID] = func(e task.ExecutionEvent) error {
			if c.closed.Load() {
				return nil
			}
			sequence++
			e.RunID, e.DispatchID, e.StreamID, e.Generation, e.SourceSequence, e.TimestampMillis = i.TaskID, i.OperationID, "stream", 1, sequence, 1
			e.Source, e.Reference = task.RuntimeEvidence, receipt.Reference
			err := event(context.Background(), e)
			if err != nil {
				c.closed.Store(true)
			}
			return err
		}
		c.mu.Unlock()
	} else if i.Action == task.Cancel && c.taken != nil {
		c.taken()
	}
	return receipt, nil
}
func (c *codexClient) Observe(ctx context.Context, binding task.Binding, at task.Reference) (clientport.Observation, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if binding != c.binding || !at.Complete(task.Codex) {
		return clientport.Observation{}, task.ErrIdentity
	}
	if c.hang != nil {
		c.hang <- struct{}{}
		<-ctx.Done()
	}
	if c.observeFails || !c.connected(ctx) {
		return clientport.Observation{}, task.ErrUnknown
	}
	if c.seen != nil {
		c.seen()
	}
	return c.turns[at.TurnID], nil
}

// connected is false for good once a read has failed. The caller holds the lock.
func (c *codexClient) connected(ctx context.Context) bool {
	if c.down || ctx.Err() != nil {
		c.severed.Store(true)
	}
	return !c.severed.Load() && !c.closed.Load()
}

func (c *codexClient) Steered(ctx context.Context, binding task.Binding, at task.Reference, messageID string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case binding != c.binding || !at.Complete(task.Codex):
		return false, task.ErrIdentity
	case c.unnamed:
		return false, task.ErrUnsupported
	case c.unread || !c.connected(ctx):
		return false, task.ErrUnknown
	}
	return slices.Contains(c.steered[at.TurnID], messageID), nil
}

func (c *codexClient) Lifecycle(ctx context.Context, binding task.Binding, at task.Reference) (task.Lifecycle, error) {
	seen, err := c.Observe(ctx, binding, at)
	return seen.Lifecycle, err
}

// NewTurn finds the one turn after the known one, if that opens with the message.
func (c *codexClient) NewTurn(ctx context.Context, binding task.Binding, known task.Reference, messageID string) (string, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if binding != c.binding || known.ThreadID == "" {
		return "", false, task.ErrIdentity
	}
	if !c.connected(ctx) {
		return "", false, task.ErrUnknown
	}
	found, passed := []string{}, known.TurnID == ""
	for _, id := range c.order {
		if passed && c.turns[id].Reference.ThreadID == known.ThreadID {
			found = append(found, id)
		}
		passed = passed || id == known.TurnID
	}
	if len(found) != 1 || c.messages[found[0]] != messageID {
		return "", false, nil
	}
	return found[0], true, nil
}
func (c *codex) sent() int { c.mu.Lock(); defer c.mu.Unlock(); return len(c.dispatched) }

// report delivers one more event of a turn, if somebody listens to it.
func (c *codex) report(operation string, event task.ExecutionEvent) error {
	c.mu.Lock()
	sink := c.sinks[operation]
	c.mu.Unlock()
	if sink == nil {
		return nil
	}
	return sink(event)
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
	// reads counts how often the grant was read.
	reads   int
	recheck error
	head    string
	// onHead runs while a create reads the revision, after it found the folder idle.
	onHead  func()
	clients []*codexClient
}

func (e *engine) Current(context.Context) (*capability.HandoffGrant, error) {
	e.reads++
	if e.published != nil {
		return nil, e.published
	}
	grant := e.grant
	grant.Authority = approval{e, grant.Selection}
	grant.RecheckJournal = grant.Authority.Recheck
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

// The agents of these tests hold no Codex, and their reading covers the project
// of the saved route alone.
func (e *engine) Journal(_ context.Context, binding task.Binding) (*capability.HandoffGrant, error) {
	if e.published != nil {
		return nil, e.published
	}
	if !binding.Same(e.grant.Selection.Binding()) {
		return nil, task.ErrIdentity
	}
	recheck := func(_ context.Context, asked task.Binding) error {
		if asked != binding {
			return task.ErrIdentity
		}
		return e.recheck
	}
	return &capability.HandoffGrant{Origin: e.grant.Origin, Selection: selection{binding: binding}, Authority: proofless{binding}, RecheckJournal: recheck,
		Sandbox: "workspace-write", ApprovalPolicy: "never", ExpiresAt: e.grant.ExpiresAt, See: true}, nil
}
func (e *engine) Stored(_ context.Context, binding task.Binding, _ bool) (publication.Candidate, error) {
	if !binding.Same(e.grant.Selection.Binding()) {
		return publication.Candidate{}, task.ErrIdentity
	}
	return publication.Candidate{}, task.ErrUnavailable
}
func (e *engine) Execute(context.Context, publication.Candidate) (*capability.HandoffGrant, error) {
	return nil, task.ErrUnavailable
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
func (a adapter) Lifecycle(ctx context.Context, binding task.Binding, at task.Reference) (task.Lifecycle, error) {
	return a.client.Lifecycle(ctx, binding, at)
}
func (a adapter) NewTurn(ctx context.Context, binding task.Binding, known task.Reference, messageID string) (string, bool, error) {
	return a.client.NewTurn(ctx, binding, known, messageID)
}
func (a adapter) Steered(ctx context.Context, binding task.Binding, at task.Reference, messageID string) (bool, error) {
	return a.client.Steered(ctx, binding, at, messageID)
}
func (a adapter) Apply(ctx context.Context, e capability.HandoffEffect) (task.Receipt, error) {
	switch e.Action {
	case task.Create:
		out, err := a.Create(ctx, tasksvc.CreateCommand{OperationID: e.OperationID, TaskID: e.TaskID, Message: e.Message, Selection: e.Selection})
		if err != nil {
			return task.Receipt{}, err
		}
		return out.Receipt, nil
	case task.Continue:
		out, err := a.ContinueExact(ctx, tasksvc.ContinueExactCommand{OperationID: e.OperationID, TaskID: e.TaskID, Message: e.Message, ExpectedDispatchID: e.DispatchID})
		if err != nil {
			return task.Receipt{}, err
		}
		return out.Receipt, nil
	case task.Message:
		out, err := a.MessageExact(ctx, tasksvc.MessageExactCommand{OperationID: e.OperationID, TaskID: e.TaskID, Message: e.Message, ExpectedDispatchID: e.DispatchID})
		if err != nil {
			return task.Receipt{}, err
		}
		return out.Receipt, nil
	}
	out, err := a.CancelExact(ctx, tasksvc.CancelExactCommand{OperationID: e.OperationID, TaskID: e.TaskID, ExpectedDispatchID: e.DispatchID, ExpectedReference: e.Expected, Replaces: e.Replaces})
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
		Origin:    codexdomain.ProfileOrigin{ProfileID: "profile", BackendGeneration: "generation", OwnerID: "owner"},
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
	e := &engine{t: t, root: taskrepo.FilesystemRoot{ProfileID: "profile", Path: path, Device: uint64(st.Dev), Inode: uint64(st.Ino)}, codex: &codex{turns: map[string]clientport.Observation{}, messages: map[string]string{}, sinks: map[string]func(task.ExecutionEvent) error{}}}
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
		Bound: func() bool { return true }, Journal: journal, Clients: next, Gate: &sync.Mutex{}, Closed: &atomic.Bool{},
		NewFlag: func() clientport.ProfileFlag { return &atomic.Bool{} }, Missing: func(v any) bool { return v == nil }})
	served, err := profile.NewHandoff(next.lifetime, build)
	if err != nil {
		e.t.Fatal(err)
	}
	if next.Service, err = New(Dependencies{Origin: g.Origin, Journal: journal, Lifetime: served, Grants: next, Work: next, Agents: next, Revisions: next, IDs: id.Random{}, Clock: next}); err != nil {
		e.t.Fatal(err)
	}
	next.rights = Rights{See: true, Create: true, Control: true}
	// The engine's clock stands still, so a look ends after its share of it.
	next.within = func(ctx context.Context, end time.Time) (context.Context, context.CancelFunc) {
		return context.WithTimeout(ctx, end.Sub(next.Now()))
	}
	next.project = func(context.Context, publication.AgentProject) (bool, error) { return true, nil }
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
	return CreateCommand{OperationID: operation, ProjectID: "project", ExpectedRevision: head, Message: "do the work"}
}
func (e *engine) created(operation string) string {
	e.t.Helper()
	before := e.codex.sent()
	out, err := forCaller(e.Service, allowed).Create(context.Background(), creating(operation))
	if err != nil || !out.Accepted || out.Receipt.State != task.Known || out.DispatchID != operation {
		e.t.Fatal("create", out, err)
	}
	if e.codex.sent() == before {
		return out.TaskID
	}
	if err := e.codex.report(operation, task.ExecutionEvent{EventID: "tool", Kind: task.ToolStarted, ItemID: "item"}); err != nil {
		e.t.Fatal("the running turn lost its connection", err)
	}
	return out.TaskID
}
func (e *engine) status(taskID string) *StatusResult {
	e.t.Helper()
	out, err := forCaller(e.Service, allowed).Status(context.Background(), StatusQuery{TaskID: taskID})
	if err != nil {
		e.t.Fatal("status", err)
	}
	return out
}
func (e *engine) rows() []Row {
	e.t.Helper()
	out, err := forCaller(e.Service, allowed).List(context.Background(), ListQuery{})
	if err != nil {
		e.t.Fatal("list", err)
	}
	return out.Rows
}

func following(taskID, dispatchID, operation string) MessageCommand {
	return MessageCommand{OperationID: operation, TaskID: taskID, DispatchID: dispatchID, Message: "and this"}
}

// held is a run whose next operation waits until the test lets it go.
func held(t *testing.T, s *serving, call func() error) (release func(), answered <-chan error) {
	t.Helper()
	inside, resume := make(chan struct{}), make(chan struct{})
	s.scripted.during = func(capability.HandoffCaller) { close(inside); <-resume }
	out := make(chan error, 1)
	go func() { out <- call() }()
	<-inside
	release = sync.OnceFunc(func() { close(resume) })
	t.Cleanup(release)
	return release, out
}

// retiring runs Retire aside and waits until it takes no more calls.
func retiring(t *testing.T, run *Run) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- run.Retire(context.Background()) }()
	for deadline := time.Now().Add(5 * time.Second); !run.retiring(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("never closed")
		}
	}
	return done
}

func pending(t *testing.T, what string, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		t.Fatal(what, err)
	case <-time.After(20 * time.Millisecond):
	}
}

func deadlines() *budget.Capability { return budget.New(time.Now, context.WithDeadline) }

// ownerWay is the engine's way for its owner: the granted selection under both
// rights, whatever the connector is granted.
type ownerWay struct {
	e     *engine
	gone  bool
	asked int
	// stopping is the way that only stops, nil for none.
	stopping *capability.HandoffGrant
	reduced  int
}

func (w *ownerWay) Stopping(_ context.Context, binding task.Binding) (*capability.HandoffGrant, error) {
	if w.stopping == nil || binding != w.stopping.Selection.Binding() {
		return nil, task.ErrUnavailable
	}
	w.reduced++
	grant := *w.stopping
	return &grant, nil
}

// proofless is the authority of a way that asks nothing of the folder.
type proofless struct{ binding task.Binding }

func (p proofless) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return task.Binding{}, task.ErrUnsupported
}

func (p proofless) Recheck(_ context.Context, binding task.Binding) error {
	if binding != p.binding {
		return task.ErrIdentity
	}
	return nil
}

// stopsOnly gives the owner the way that only stops, beside the live one.
func (w *ownerWay) stopsOnly() *ownerWay {
	grant := w.e.grant
	binding := grant.Selection.Binding()
	grant.See, grant.Control, grant.Capabilities = true, true, task.Capabilities{Cancel: true}
	grant.Selection, grant.Authority = selection{binding: binding, approval: "stop only"}, proofless{binding}
	w.stopping = &grant
	return w
}

func (w *ownerWay) Owner(_ context.Context, binding task.Binding) (*capability.HandoffGrant, error) {
	w.asked++
	grant := w.e.grant
	if w.gone || binding != grant.Selection.Binding() {
		return nil, task.ErrUnavailable
	}
	grant.See, grant.Control, grant.Authority = true, true, approval{w.e, grant.Selection}
	return &grant, nil
}

// switchedOff takes everything from the connector: no right and no route.
func (e *engine) switchedOff() *engine {
	e.grant.See, e.grant.Control, e.published = false, false, task.ErrUnavailable
	return e
}

func (e *engine) owner(ways capability.HandoffOwners) *ownerCalls {
	e.t.Helper()
	o, err := newOwner(e.d, ways)
	if err != nil {
		e.t.Fatal(err)
	}
	return o
}

func pressing(taskID, operation string) OwnerStop {
	return OwnerStop{OperationID: operation, TaskID: taskID, DispatchID: "op"}
}

// asking is a lifetime whose create, message and status wait for a Codex that does
// not answer.
type asking struct {
	*scripted
	began chan struct{}
}

func (a asking) For(caller capability.HandoffCaller, _ capability.ProjectAccess) calls {
	return waitingCall{a.scripted.For(caller, nil), a.began}
}

type waitingCall struct {
	calls
	began chan struct{}
}

func (a waitingCall) Create(ctx context.Context, c CreateCommand) (*CreateResult, error) {
	execution, cancel := deadlines().Execution(ctx)
	defer cancel()
	close(a.began)
	<-execution.Done()
	if ctx.Err() != nil {
		return nil, task.ErrUnavailable // Nothing could be settled any more.
	}
	return &CreateResult{TaskID: named, Accepted: true, Receipt: task.Receipt{State: task.Uncertain}}, nil
}

// Message is one whose intent was not stored yet.
func (a waitingCall) Message(ctx context.Context, _ MessageCommand) (*MessageResult, error) {
	execution, cancel := deadlines().Execution(ctx)
	defer cancel()
	close(a.began)
	<-execution.Done()
	return nil, task.ErrUnavailable
}

func (a waitingCall) Status(ctx context.Context, _ StatusQuery) (*StatusResult, error) {
	close(a.began)
	<-ctx.Done()
	return nil, task.ErrUnavailable
}

// ownerScript answers the owner's operations with what the test put there.
type ownerScript struct {
	rows    []OwnedRow
	stopped StopResult
	err     error
	stops   []OwnerStop
	// bounded says whether a stop came with a deadline.
	bounded bool
}

func (o *ownerScript) List(context.Context) ([]OwnedRow, error) { return o.rows, o.err }

func (o *ownerScript) Stop(ctx context.Context, c OwnerStop) (*StopResult, error) {
	o.stops = append(o.stops, c)
	_, o.bounded = ctx.Deadline()
	if o.err != nil {
		return nil, o.err
	}
	return &o.stopped, nil
}

const named = "t-0123456789abcdef01234567"

func deadline() string {
	return strconv.FormatInt(time.Now().Add(15*time.Second).UnixMilli(), 10)
}

type wall struct{}

func (wall) Now() time.Time { return time.Now() }

// scripted answers each operation with what the test put there, after during.
type scripted struct {
	during  func(capability.HandoffCaller)
	err     error
	called  int
	message string
	// evidence says whether the last status asked for it.
	evidence bool
}

func (s *scripted) ask(caller capability.HandoffCaller) error {
	s.called++
	if s.during != nil {
		s.during(caller)
	}
	return s.err
}

// scriptedCall is the scripted lifetime for one caller.
type scriptedCall struct {
	*scripted
	caller capability.HandoffCaller
}

func (s *scripted) For(caller capability.HandoffCaller, _ capability.ProjectAccess) calls {
	return scriptedCall{s, caller}
}

func (s scriptedCall) Catalogue(context.Context, CatalogueQuery) (*CatalogueResult, error) {
	return &CatalogueResult{}, s.ask(s.caller)
}

func (s scriptedCall) List(_ context.Context, q ListQuery) (*ListResult, error) {
	s.message = "list " + strconv.Itoa(q.Limit) + " " + q.Cursor
	return &ListResult{}, s.ask(s.caller)
}

func (s scriptedCall) Status(_ context.Context, q StatusQuery) (*StatusResult, error) {
	s.evidence, s.message = q.IncludeEvidence, "status "+q.TaskID
	return &StatusResult{}, s.ask(s.caller)
}

func (s scriptedCall) Result(_ context.Context, q ResultQuery) (*ResultResult, error) {
	s.message = "result " + q.TaskID + " " + q.DispatchID
	return &ResultResult{}, s.ask(s.caller)
}

func (s scriptedCall) Operation(_ context.Context, q OperationQuery) (*OperationResult, error) {
	s.message = "operation " + q.OperationID
	return &OperationResult{}, s.ask(s.caller)
}

func (s scriptedCall) Create(_ context.Context, c CreateCommand) (*CreateResult, error) {
	s.message = strings.Join([]string{"create", c.OperationID, c.ProjectID, c.ExpectedRevision, c.Message}, " ")
	return &CreateResult{TaskID: named, Accepted: true}, s.ask(s.caller)
}

func (s scriptedCall) Message(_ context.Context, c MessageCommand) (*MessageResult, error) {
	s.message = strings.Join([]string{"message", c.OperationID, c.TaskID, c.DispatchID, c.Message}, " ")
	return &MessageResult{Accepted: true}, s.ask(s.caller)
}

func (s scriptedCall) Continue(_ context.Context, c ContinueCommand) (*ContinueResult, error) {
	s.message = strings.Join([]string{"continue", c.OperationID, c.TaskID, c.DispatchID, c.Message}, " ")
	return &ContinueResult{Accepted: true}, s.ask(s.caller)
}

func (s scriptedCall) Stop(_ context.Context, c StopCommand) (*StopResult, error) {
	s.message = strings.Join([]string{"stop", c.OperationID, c.TaskID, c.DispatchID}, " ")
	return &StopResult{Requested: true}, s.ask(s.caller)
}

type granting struct {
	sandbox string
	err     error
	asked   int
}

func (g *granting) Current(context.Context) (*capability.HandoffGrant, error) {
	g.asked++
	if g.err != nil {
		return nil, g.err
	}
	return &capability.HandoffGrant{Sandbox: g.sandbox}, nil
}

// slotted is one slot whose lease and publication a test withdraws.
type slotted struct {
	refused, withdrawn, expired, stopped atomic.Bool
	kinds                                []string
	// asked runs while the lease is asked whether it still stands.
	asked func()
}

func (s *slotted) lease(kind string) capability.HandoffLease {
	return func(context.Context) (time.Time, func(context.Context) error, error) {
		s.kinds = append(s.kinds, kind)
		if s.refused.Load() {
			return time.Time{}, nil, task.ErrState
		}
		return time.Now().Add(20 * time.Second), func(context.Context) error {
			if s.asked != nil {
				s.asked()
			}
			if s.expired.Load() {
				return task.ErrState
			}
			return nil
		}, nil
	}
}

func (s *slotted) slot() capability.HandoffSlot {
	return capability.HandoffSlot{Project: func(context.Context, projectdomain.AgentProject) (bool, error) { return true, nil }, Read: s.lease("read"), Write: s.lease("write"), Published: func(context.Context) error {
		if s.withdrawn.Load() {
			return task.ErrState
		}
		return nil
	}, Stopped: func(context.Context) func(context.Context) bool {
		return func(context.Context) bool { return s.stopped.Load() }
	}}
}

// serving is a run over scripted operations.
type serving struct {
	*Run
	scripted *scripted
	owner    *ownerScript
	grants   *granting
	slotted  *slotted
	opens    int
	opening  error
	retired  atomic.Int32
}

// unopened opens a lifetime without ports, over which nothing is served.
func unopened() (Dependencies, error) { return Dependencies{}, nil }

func parts() RunDependencies {
	return RunDependencies{Rights: Rights{See: true}, Grants: &granting{}, Open: unopened, Budget: deadlines(), Clock: wall{}, WithDeadline: context.WithDeadline,
		Retire: func(context.Context, func(context.Context) bool) error { return nil }}
}

func served(rights Rights, ways capability.HandoffOwners) *serving {
	s := &serving{scripted: &scripted{}, owner: &ownerScript{}, grants: &granting{sandbox: "workspace-write"}, slotted: &slotted{}}
	d := parts()
	d.Rights, d.Grants, d.Ways = rights, s.grants, ways
	d.Retire = func(ctx context.Context, join func(context.Context) bool) error {
		s.retired.Add(1)
		join(ctx)
		return nil
	}
	if s.Run = NewRun(d); s.Run == nil {
		return s
	}
	s.tasks = opened(func() (tasks, error) { s.opens++; return s.scripted.For, s.opening })
	if ways != nil {
		s.owned = opened(func() (ownedTasks, error) { s.opens++; return s.owner, s.opening })
	}
	return s
}

func (s *serving) connector() *Connector { return s.Over(s.slotted.slot()) }

func (s *serving) create() error {
	_, err := s.connector().Create(context.Background(), CreateCommand{OperationID: "operation", DeadlineMillis: deadline(), ProjectID: "project", ExpectedRevision: head, Message: "do the work"})
	return err
}

func (s *serving) catalogue() error {
	_, err := s.connector().Catalogue(context.Background(), CatalogueQuery{})
	return err
}

// changes make each change of a task with what names it.
var changes = map[string]func(context.Context, *Connector) (any, error){
	"create": func(ctx context.Context, c *Connector) (any, error) {
		return c.Create(ctx, CreateCommand{OperationID: "operation", DeadlineMillis: deadline(), ProjectID: "project", ExpectedRevision: head, Message: "do the work"})
	},
	"message": func(ctx context.Context, c *Connector) (any, error) {
		return c.Message(ctx, MessageCommand{OperationID: "operation", DeadlineMillis: deadline(), TaskID: named, DispatchID: "dispatch", Message: "go on"})
	},
	"continue": func(ctx context.Context, c *Connector) (any, error) {
		return c.Continue(ctx, ContinueCommand{OperationID: "operation", DeadlineMillis: deadline(), TaskID: named, DispatchID: "dispatch", Message: "go on"})
	},
	"stop": func(ctx context.Context, c *Connector) (any, error) {
		return c.Stop(ctx, StopCommand{OperationID: "operation", DeadlineMillis: deadline(), TaskID: named, DispatchID: "dispatch"})
	},
}
