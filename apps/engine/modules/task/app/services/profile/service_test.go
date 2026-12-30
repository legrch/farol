package profile

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Port doubles only: no journal storage, provider, Chat owner or wire surface is
// exercised here. The whole-graph behaviour is covered from composition.

type refusal struct {
	code  string
	cause error
}

func (r *refusal) Error() string { return r.code }
func (r *refusal) Unwrap() error { return r.cause }

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var r *refusal
	if !errors.As(err, &r) || r.code != code {
		t.Fatalf("refusal %v, want %s", err, code)
	}
}

// classified is how composition wraps a port or domain error.
func wantClassified(t *testing.T, err, cause error) {
	t.Helper()
	wantCode(t, err, "classified")
	if !errors.Is(err, cause) {
		t.Fatalf("classified %v lost %v", err, cause)
	}
}

type fixtureSelection struct {
	binding task.Binding
	follows bool
	socket  string
}

func (s fixtureSelection) Binding() task.Binding { return s.binding }
func (s fixtureSelection) Follows() bool         { return s.follows }

type fixtureRoute struct {
	repo.SelectedJournal
	f       *fixture
	scope   task.CurrentBinding
	op      *repo.Operation
	state   *repo.Snapshot
	current *task.CurrentBinding
	errs    map[string]error
	fenced  atomic.Int32
}

func (r *fixtureRoute) Lookup(context.Context, string) (*repo.Operation, error) {
	r.f.log("lookup")
	return r.op, r.errs["lookup"]
}
func (r *fixtureRoute) Read(context.Context, string) (*repo.Snapshot, error) {
	r.f.log("read")
	if r.f.onRead != nil {
		r.f.onRead()
	}
	if r.state == nil {
		return nil, r.errs["read"]
	}
	copy := *r.state
	return &copy, r.errs["read"]
}
func (r *fixtureRoute) WithCurrent(_ context.Context, inspect func(*task.CurrentBinding) error) error {
	r.f.log("current")
	if err := r.errs["current"]; err != nil {
		return err
	}
	return inspect(r.current)
}
func (r *fixtureRoute) Selection() task.CurrentBinding { return r.scope }
func (r *fixtureRoute) Fence() {
	if !r.f.closed.Load() {
		r.f.t.Error("route fenced before the lifetime closed")
	}
	r.fenced.Add(1)
	r.f.events = append(r.f.events, "fence")
}
func (r *fixtureRoute) Revoke(context.Context) error { return nil }
func (r *fixtureRoute) Sendable(action task.Action) error {
	r.f.log("sendable")
	r.f.asked = action
	return r.errs["sendable"]
}

type fixtureOwner struct {
	f  *fixture
	id string
}

func (o *fixtureOwner) Select(b task.CurrentBinding) (repo.SelectedJournal, error) {
	if o.f.routeErr != nil {
		return nil, o.f.routeErr
	}
	route := &fixtureRoute{f: o.f, scope: b, errs: map[string]error{}}
	o.f.routes = append(o.f.routes, route)
	return route, nil
}

type fixtureClient struct {
	clientport.ProfileClient
	f   *fixture
	err error
	// closes counts the calls; abandoned records one whose context was over.
	closes    int
	abandoned bool
	ended     task.Reference
}

// Ended may wait for a report that asks the grant, which takes the gate.
func (c *fixtureClient) Ended() task.Reference {
	if !c.f.gate.TryLock() {
		c.f.t.Error("a client is asked for an end under the gate")
		return c.ended
	}
	c.f.gate.Unlock()
	return c.ended
}

func (c *fixtureClient) Close(ctx context.Context) error {
	c.closes++
	c.abandoned = ctx.Err() != nil
	c.f.events = append(c.f.events, "client")
	return c.err
}

type fixture struct {
	t        *testing.T
	gate     sync.Mutex
	closed   atomic.Bool
	service  *Service
	bound    bool
	chats    map[string]peer.ProfileChat
	calls    []string
	events   []string
	routes   []*fixtureRoute
	routeErr error
	ownerErr error
	owners   int

	// client construction
	opened     []*fixtureClient
	open       func(clientport.ProfileClient) (clientport.ProfileClient, error)
	grant      func(context.Context, task.Binding) error
	dispatch   func(context.Context, task.Intent) error
	journalErr error
	onJournal  func()
	onRead     func()
	parentErr  error
	unreadable bool
	found      *repo.Operation
	lookupErr  error
	asked      task.Action
	onParent   func()

	authority *fixtureAuthority
}

func (f *fixture) log(call string) {
	if !f.gate.TryLock() {
		f.t.Error("lifetime gate held across a port call", call)
	} else {
		f.gate.Unlock()
	}
	f.calls = append(f.calls, call)
}
func (f *fixture) held() {
	if f.gate.TryLock() {
		f.gate.Unlock()
		f.t.Error("Close can pass between client construction and registration")
	}
}
func (f *fixture) Owner(id string) (repo.ProfileOwner, error) {
	if f.ownerErr != nil {
		return nil, f.ownerErr
	}
	f.owners++
	return &fixtureOwner{f: f, id: id}, nil
}
func (f *fixture) Unreadable() bool { return f.unreadable }
func (f *fixture) RejectUnstarted(context.Context, repo.Snapshot) error {
	return task.ErrUnavailable
}
func (f *fixture) Release(context.Context, string, task.Release, uint64) (uint64, error) {
	return 0, task.ErrUnavailable
}
func (f *fixture) List(context.Context) ([]repo.ProfileTask, error) {
	return nil, task.ErrUnavailable
}
func (f *fixture) Lookup(context.Context, string) (*repo.Operation, error) {
	f.log("journal")
	return f.found, f.lookupErr
}
func (f *fixture) Read(context.Context, string) (*repo.Snapshot, error) {
	return nil, task.ErrUnavailable
}
func (f *fixture) Close() error {
	f.events = append(f.events, "journal")
	if f.onJournal != nil {
		f.onJournal()
	}
	return f.journalErr
}
func (f *fixture) Open(_ clientport.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (clientport.ProfileClient, error) {
	f.held()
	f.grant, f.dispatch = grant, dispatch
	client := &fixtureClient{f: f}
	f.opened = append(f.opened, client)
	if f.open != nil {
		return f.open(client)
	}
	return client, nil
}

type fixtureAuthority struct {
	f             *fixture
	resolve       error
	recheck       error
	parent        error
	after         func()
	resolvedValue task.Binding
}

func (a *fixtureAuthority) Resolve(context.Context, task.Selection) (task.Binding, error) {
	a.f.log("resolve")
	a.run()
	return a.resolvedValue, a.resolve
}
func (a *fixtureAuthority) Recheck(context.Context, task.Binding) error {
	a.f.log("recheck")
	a.run()
	return a.recheck
}
func (a *fixtureAuthority) RecheckParent(context.Context, task.Parent) error {
	a.f.log("delegated-parent")
	a.run()
	return a.parent
}
func (a *fixtureAuthority) run() {
	if a.after != nil {
		a.after()
	}
}

type fixtureParent struct{ f *fixture }

func (p *fixtureParent) RecheckParent(context.Context, task.Parent) error {
	p.f.log("parent")
	if p.f.onParent != nil {
		p.f.onParent()
	}
	return p.f.parentErr
}

func fixtureBinding() task.Binding {
	root := task.Root{Path: "/fixture/project", Device: "1", Inode: "2", GitCommonDirectory: "/fixture/project/.git"}
	return task.Binding{Provider: task.Codex, ProfileID: "profile", HostID: "host", ProjectID: "project", WorkspaceID: "workspace", Project: root, Writer: root, ModelAlias: "alias", Model: "model", Effort: "high", ConfigDigest: strings.Repeat("a", 64)}
}

func fixtureChat(f *fixture) peer.ProfileChat {
	return peer.ProfileChat{
		Binding: peer.ProfileChatBinding{ProfileID: "profile", BackendGeneration: "generation", OwnerID: "owner", SessionID: "chat-session", TaskID: "chat-task", TaskEpoch: 1, ParticipantID: "chat-participant", TurnID: "chat-turn", OperationID: "chat-operation", TurnGeneration: 1},
		Admission: func() (func(task.Parent) (peer.ProfileParent, error), error) {
			return func(task.Parent) (peer.ProfileParent, error) { return &fixtureParent{f}, nil }, nil
		},
	}
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, bound: true, chats: map[string]peer.ProfileChat{}}
	f.authority = &fixtureAuthority{f: f}
	f.chats["chat"] = fixtureChat(f)
	f.service = New(Dependencies{OwnerID: "owner", ProfileID: "profile", BackendGeneration: "generation",
		Bound:   func() bool { return f.bound },
		Journal: f, Clients: f, Gate: &f.gate, Closed: &f.closed,
		NewFlag: func() clientport.ProfileFlag { return &atomic.Bool{} },
		Chats: func(handle string) (peer.ProfileChat, error) {
			f.log("chats")
			chat, ok := f.chats[handle]
			if !ok {
				return peer.ProfileChat{}, errors.New("unknown handle")
			}
			return chat, nil
		},
		Missing: func(v any) bool {
			value := reflect.ValueOf(v)
			return v == nil || value.Kind() == reflect.Pointer && value.IsNil()
		},
		Refuse:   func(code string) error { return &refusal{code: code} },
		Classify: func(err error) error { return &refusal{code: "classified", cause: err} },
	})
	return f
}

func (f *fixture) turn() capability.ProfileTurn {
	return capability.ProfileTurn{
		Scope:     task.CurrentBinding{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn"},
		Selection: fixtureSelection{binding: fixtureBinding(), follows: true},
		Authority: f.authority, ChatHandle: "chat",
		Parent: task.Parent{ThreadID: "parent", TurnID: "parent-turn"},
	}
}

func (f *fixture) selection(turn capability.ProfileTurn) Selection {
	return Selection{Lifetime: f.service, Turn: turn, Build: func(route repo.SelectedJournal, _ clientport.ProfileClient, _ peer.Authority) (any, error) {
		return route, nil
	}}
}

func (f *fixture) selected(t *testing.T, turn capability.ProfileTurn) *fixtureRoute {
	t.Helper()
	if _, err := f.selection(turn).Select(context.Background(), SelectCommand{}); err != nil {
		t.Fatal(err)
	}
	return f.routes[len(f.routes)-1]
}

func (f *fixture) retained(t *testing.T, ids ...string) *RetainedResult {
	t.Helper()
	out, err := f.service.Retained(context.Background(), RetainedQuery{TaskIDs: ids, Clients: true})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

type selectorFixture struct {
	*fixture
	selector  *Selector
	ids       int
	idErr     error
	published []capability.ProfileTurn
	refused   error
	onPublish func()
	// retain alters what the surface selects; nil selects the published turn.
	retain func(capability.ProfileTurn) *capability.ProfileTurn
}

func newSelectorFixture(t *testing.T) *selectorFixture {
	t.Helper()
	f := &selectorFixture{fixture: newFixture(t)}
	var gate sync.Mutex
	selector, err := NewSelector(f.service, SelectorDependencies{Gate: &gate,
		NewID: func() (string, error) {
			f.ids++
			return "id-" + strconv.Itoa(f.ids), f.idErr
		},
		ValidID: func(v string) bool { return v != "" },
		Surface: func(ctx context.Context, turn capability.ProfileTurn, confirm func() error) (string, error) {
			if f.refused != nil {
				return "", f.refused
			}
			chosen := &turn
			if f.retain != nil {
				chosen = f.retain(turn)
			}
			if chosen != nil {
				if _, err := f.selection(*chosen).Select(ctx, SelectCommand{}); err != nil {
					return "", err
				}
			}
			f.published = append(f.published, turn)
			if f.onPublish != nil {
				f.onPublish()
			}
			if confirm != nil {
				if err := confirm(); err != nil {
					return "", err
				}
			}
			return "handle-" + strconv.Itoa(len(f.published)), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.selector = selector
	return f
}

func (f *selectorFixture) start() Start {
	return Start{Selector: f.selector, Origin: ownOrigin, Source: &publishedFixture{f: f}}
}

func (f *selectorFixture) beginCommand() BeginCommand {
	in := f.turn()
	return BeginCommand{ChatHandle: in.ChatHandle, Parent: in.Parent}
}

// completed begins a turn and settles its journal the way a finished dispatch does.
func (f *selectorFixture) completed(t *testing.T) (string, *fixtureRoute) {
	t.Helper()
	out, err := f.start().Begin(context.Background(), f.beginCommand())
	if err != nil {
		t.Fatal(err)
	}
	route := f.routes[len(f.routes)-1]
	f.settle(route, f.published[len(f.published)-1])
	return out.HandleID, route
}

func (f *selectorFixture) settle(route *fixtureRoute, turn capability.ProfileTurn) {
	b := turn.Scope
	route.state = &repo.Snapshot{Revision: 1, Task: task.Task{ID: b.TaskID, Binding: turn.Selection.Binding(), Parent: turn.Parent, Admission: task.ExecutionAdmission{State: task.AdmissionClosed, Binding: task.AdmissionBinding{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID}}, Run: task.Run{DispatchID: "dispatch", Lifecycle: task.Completed, Reference: task.Reference{ThreadID: "thread", TurnID: "provider-turn"}}}}
}

func (f *selectorFixture) follow(handle string) (*ContinueResult, error) {
	return f.selector.Continue(context.Background(), ContinueCommand{HandleID: handle, DispatchID: "dispatch", ChatHandle: "chat"})
}

func TestNewSelectorNeedsAnOpenLifetime(t *testing.T) {
	if s, err := NewSelector(nil, SelectorDependencies{}); s != nil || err != task.ErrUnavailable {
		t.Fatal(s, err)
	}
	f := newFixture(t)
	f.closed.Store(true)
	s, err := NewSelector(f.service, SelectorDependencies{})
	if s != nil {
		t.Fatal("selector over a closed lifetime")
	}
	wantCode(t, err, "TASK_RUNTIME_OWNER_UNAVAILABLE")
}

func TestSelectorThatWasNeverBuiltRefusesEverySelection(t *testing.T) {
	ctx := context.Background()
	for _, absent := range []*Selector{nil, {}} {
		//nolint:staticcheck // A nil context is one of the refused inputs.
		if err := absent.Ready(nil); err != task.ErrInvalid {
			t.Fatal(err)
		}
		if err := absent.Ready(ctx); err != task.ErrInvalid {
			t.Fatal(err)
		}
		for _, call := range []func() error{
			func() error { _, err := (Start{Selector: absent}).Begin(ctx, BeginCommand{}); return err },
			func() error { _, err := absent.Continue(ctx, ContinueCommand{}); return err },
		} {
			if err := call(); err != task.ErrInvalid {
				t.Fatal(err)
			}
		}
	}
}

// Port doubles only: no filesystem, facade, runtime or Chat registry is
// exercised here. The composed behaviour is covered from composition.

type workflowControl struct {
	label   string
	binding *task.Binding
	err     error
}

type workflowStore struct {
	f    *workflowFixture
	plan wf.Plan
	op   *repo.Operation
	errs map[string]error
}

func (s *workflowStore) Plan(context.Context, string) (wf.Plan, error) {
	s.f.note("plan")
	return s.plan, s.errs["plan"]
}
func (s *workflowStore) Lookup(context.Context, string) (*repo.Operation, error) {
	s.f.note("operation")
	return s.op, s.errs["operation"]
}

type workflowParentPeer struct {
	f     *workflowFixture
	label string
}

func (p *workflowParentPeer) RecheckParent(context.Context, task.Parent) error {
	p.f.note("parent " + p.label)
	if p.f.duringParent != nil {
		p.f.duringParent()
	}
	return p.f.parentErrs[p.label]
}

type workflowComposerFake struct{ capability.WorkflowComposer }

// workflowFixture is a lifetime with two selected Tasks and the collaborators of
// one captured workflow, logging every read in order.
type workflowFixture struct {
	*fixture
	calls   []string
	chat    peer.WorkflowChat
	chatErr error
	store   *workflowStore
	stored  repo.WorkflowStore
	peers   []peer.ProfileParent

	duringParent func()
	duringRound  func()
	parentErrs   map[string]error
	roundErr     error
	runnerErr    error
}

func (f *workflowFixture) note(call string) { f.calls = append(f.calls, call) }

func (f *workflowFixture) Facade(v any) bool { _, ok := v.(*workflowControl); return ok }
func (f *workflowFixture) Resolve(_ context.Context, v any, in capability.WorkflowSelection) (*task.Binding, any, error) {
	c := v.(*workflowControl)
	f.note("resolve " + c.label)
	return c.binding, "answer " + c.label, c.err
}

func (f *workflowFixture) round(call string) (wf.Report, error) {
	f.note(call)
	if f.duringRound != nil {
		f.duringRound()
	}
	return wf.Report{WorkflowID: "workflow"}, f.roundErr
}
func (f *workflowFixture) Activate(context.Context, wf.Plan, wf.Budget) (wf.Report, error) {
	return f.round("activate")
}
func (f *workflowFixture) Reconnect(context.Context, string, wf.Budget) (wf.Report, error) {
	return f.round("reconnect")
}
func (f *workflowFixture) Cancel(context.Context, string) (wf.Report, error) {
	return f.round("cancel")
}
func (f *workflowFixture) Deliver(context.Context, string) (wf.Report, error) {
	return f.round("deliver")
}

func (f *workflowFixture) dependencies() WorkflowDependencies {
	composer := &workflowComposerFake{}
	return WorkflowDependencies{
		Composer: composer,
		Chats: func(handle string) (peer.WorkflowChat, error) {
			f.note("chat")
			if handle != f.chat.ID {
				return peer.WorkflowChat{}, errors.New("unknown handle")
			}
			return f.chat, f.chatErr
		},
		Stores:   func() (repo.WorkflowStore, bool) { f.note("store"); return f.stored, f.stored != nil },
		Controls: f,
		Runners: func(store repo.WorkflowStore, routes capability.WorkflowRoutes, got capability.WorkflowComposer, parents capability.WorkflowParents, capacity int) (capability.WorkflowRunner, error) {
			f.note("runner")
			if store != f.stored || routes == nil || got != composer || parents == nil || capacity < 1 {
				f.t.Error("runner built over something else than the capture", store, capacity)
			}
			return f, f.runnerErr
		},
	}
}

func workflowScope(taskID, turnID string) task.CurrentBinding {
	return task.CurrentBinding{OwnerID: "owner", SessionID: "session", TaskID: taskID, TaskEpoch: 1, ParticipantID: "participant", TurnID: turnID}
}

// choose selects one turn whose control is a labelled double.
func (f *workflowFixture) choose(t *testing.T, scope task.CurrentBinding, chat string) *workflowControl {
	t.Helper()
	turn := f.turn()
	turn.Scope, turn.ChatHandle = scope, chat
	binding := fixtureBinding()
	control := &workflowControl{label: scope.TaskID + "/" + scope.TurnID, binding: &binding}
	command := f.selection(turn)
	command.Build = func(repo.SelectedJournal, clientport.ProfileClient, peer.Authority) (any, error) { return control, nil }
	if _, err := command.Select(context.Background(), SelectCommand{}); err != nil {
		t.Fatal(err)
	}
	return control
}

func newWorkflowFixture(t *testing.T) *workflowFixture {
	t.Helper()
	f := &workflowFixture{fixture: newFixture(t), parentErrs: map[string]error{}}
	f.fixture.chats["other"] = fixtureChat(f.fixture)
	conversation := new(int)
	f.chat = peer.WorkflowChat{ID: "chat", Conversation: conversation, Binding: f.fixture.chats["chat"].Binding}
	f.store = &workflowStore{f: f, errs: map[string]error{}, plan: workflowPlan("first")}
	f.stored = f.store
	return f
}

func workflowPlan(taskID string) wf.Plan {
	return wf.Plan{ID: "workflow", Parent: wf.Parent{ThreadID: "parent", TurnID: "parent-turn"}, Steps: []wf.Step{{ID: "step", TaskID: taskID, OperationID: "create", CancelOperationID: "cancel", DeliveryOperationID: "deliver", Required: []wf.Capability{wf.CapabilityCreate}, Output: wf.Output{Kind: wf.OutputText, MaxBytes: 16}}}}
}

func (f *workflowFixture) captureCommand(scopes ...task.CurrentBinding) CaptureCommand {
	return CaptureCommand{Scope: scopes, ChatHandle: "chat", Parent: task.Parent{ThreadID: "parent", TurnID: "parent-turn"}, Capacity: 1}
}

// captured selects "first" and "second" and captures them in the reverse order.
func (f *workflowFixture) captured(t *testing.T) (w *Workflow, first, second *workflowControl) {
	t.Helper()
	first = f.choose(t, workflowScope("first", "turn"), "chat")
	second = f.choose(t, workflowScope("second", "turn"), "chat")
	w, err := CaptureWorkflow(context.Background(), f.service, f.dependencies(), f.captureCommand(workflowScope("second", "turn"), workflowScope("first", "turn")))
	if err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	return w, first, second
}

// labelParents names the parent of each captured turn in selection order.
func (f *workflowFixture) labelParents(t *testing.T, w *Workflow) {
	t.Helper()
	for id, held := range w.turns {
		held.selected.authority.parent = &workflowParentPeer{f: f, label: id}
		record := f.service.tasks[id]
		registered := record.turns[held.scope]
		registered.authority.parent = held.selected.authority.parent
		record.turns[held.scope] = registered
		w.turns[id] = held
	}
}

func TestWorkflowRefusesAReplacedChatTurnOrAssociation(t *testing.T) {
	for name, change := range map[string]func(*workflowFixture){
		"binding":      func(f *workflowFixture) { f.chat.Binding.TurnGeneration++ },
		"conversation": func(f *workflowFixture) { f.chat.Conversation = new(int) },
		"handle":       func(f *workflowFixture) { f.chatErr = errors.New("gone") },
		"control": func(f *workflowFixture) {
			registered := f.service.tasks["first"].turns[workflowScope("first", "turn")]
			registered.control = &workflowControl{}
			f.service.tasks["first"].turns[workflowScope("first", "turn")] = registered
		},
		"turn": func(f *workflowFixture) {
			delete(f.service.tasks["second"].turns, workflowScope("second", "turn"))
		},
		"parent": func(f *workflowFixture) { f.service.tasks["second"].parent.TurnID = "later" },
		"task":   func(f *workflowFixture) { delete(f.service.tasks, "first") },
	} {
		f := newWorkflowFixture(t)
		w, _, _ := f.captured(t)
		change(f)
		if _, err := w.Selected(context.Background(), "first"); err != wf.ErrWorkflowIdentity {
			t.Fatal(name, err)
		}
	}
}

func checkRound(t *testing.T, name string, round func(*Workflow) (bool, wf.Report, error)) {
	t.Helper()
	f := newWorkflowFixture(t)
	w, _, _ := f.captured(t)
	// The engine's error keeps its report.
	f.roundErr = errors.New("engine refused")
	if ok, report, err := round(w); !ok || report.WorkflowID != "workflow" || err != f.roundErr {
		t.Fatal(ok, report, err)
	}
	want := []string{"chat", "store", name, "chat", "store"}
	if name != "activate" {
		want = []string{"chat", "store", "plan", "chat", "store", name, "chat", "store"}
	}
	if !slices.Equal(f.calls, want) {
		t.Fatal("order", f.calls)
	}
	// A withdrawal during the round outranks what the engine answered.
	f.duringRound = func() { f.chat.Binding.TurnGeneration++ }
	if ok, _, err := round(w); ok || err != wf.ErrWorkflowIdentity {
		t.Fatal("engine answer outlived the turn", ok, err)
	}
	f.calls, f.duringRound = nil, nil
	if ok, _, err := round(w); ok || err != wf.ErrWorkflowIdentity || slices.Contains(f.calls, name) || slices.Contains(f.calls, "plan") {
		t.Fatal("round started over a replaced turn", ok, err, f.calls)
	}
}

func TestWorkflowAdmitsOnlyPlansOverItsOwnTasksAndParent(t *testing.T) {
	ctx := context.Background()
	f := newWorkflowFixture(t)
	w, _, _ := f.captured(t)
	foreign := workflowPlan("first")
	foreign.Parent.TurnID = "another"
	for name, c := range map[string]struct {
		plan wf.Plan
		want error
	}{
		"invalid": {wf.Plan{}, wf.ErrWorkflowInvalid},
		"parent":  {foreign, wf.ErrWorkflowIdentity},
		"task":    {workflowPlan("absent"), wf.ErrWorkflowIdentity},
	} {
		if out, err := w.Activate(ctx, ActivateCommand{Plan: c.plan}); out != nil || err != c.want {
			t.Fatal(name, out, err)
		}
		f.store.plan = c.plan
		if out, err := w.Cancel(ctx, CancelCommand{WorkflowID: "workflow"}); out != nil || err != c.want {
			t.Fatal(name, out, err)
		}
	}
	missing := errors.New("no plan")
	f.store.errs["plan"] = missing
	if out, err := w.Deliver(ctx, DeliverCommand{WorkflowID: "workflow"}); out != nil || err != missing {
		t.Fatal(out, err)
	}
	if slices.Contains(f.calls, "activate") || slices.Contains(f.calls, "cancel") || slices.Contains(f.calls, "deliver") {
		t.Fatal("refused plan reached the runner", f.calls)
	}
}

func TestWorkflowRecheckAsksEachDistinctParentOnceInCaptureOrder(t *testing.T) {
	ctx := context.Background()
	parent := wf.Parent{ThreadID: "parent", TurnID: "parent-turn"}
	f := newWorkflowFixture(t)
	w, _, _ := f.captured(t)
	f.labelParents(t, w)
	if err := w.Recheck(ctx, parent); err != nil {
		t.Fatal(err)
	}
	if want := []string{"chat", "store", "parent second", "parent first", "chat", "store"}; !slices.Equal(f.calls, want) {
		t.Fatal("order", f.calls)
	}
	f.calls = nil
	if err := w.Recheck(ctx, wf.Parent{ThreadID: "parent", TurnID: "another"}); err != wf.ErrWorkflowIdentity || slices.Contains(f.calls, "parent second") {
		t.Fatal("foreign parent reached a peer", err, f.calls)
	}
	broken := errors.New("parent gone")
	f.parentErrs["second"], f.calls = broken, nil
	if err := w.Recheck(ctx, parent); err != broken || slices.Contains(f.calls, "parent first") {
		t.Fatal(err, f.calls)
	}
	delete(f.parentErrs, "second")
	f.duringParent = func() { f.chat.Binding.TurnGeneration++ }
	if err := w.Recheck(ctx, parent); err != wf.ErrWorkflowIdentity {
		t.Fatal("turn replaced during the parent reads was accepted", err)
	}

	f = newWorkflowFixture(t)
	w, _, _ = f.captured(t)
	f.labelParents(t, w)
	shared := w.turns["second"].selected.authority.parent
	held := w.turns["first"]
	held.selected.authority.parent = shared
	w.turns["first"] = held
	record := f.service.tasks["first"]
	registered := record.turns[held.scope]
	registered.authority.parent = shared
	record.turns[held.scope] = registered
	if err := w.Recheck(ctx, parent); err != nil {
		t.Fatal(err)
	}
	if want := []string{"chat", "store", "parent second", "chat", "store"}; !slices.Equal(f.calls, want) {
		t.Fatal("shared parent asked twice", f.calls)
	}
}

func TestWorkflowOriginalUsesTheControlOfTheIssuingTurn(t *testing.T) {
	ctx := context.Background()
	f := newWorkflowFixture(t)
	earlier := f.choose(t, workflowScope("first", "turn"), "chat")
	f.choose(t, workflowScope("first", "foreign"), "other")
	current := f.choose(t, workflowScope("first", "current"), "chat")
	w, err := CaptureWorkflow(ctx, f.service, f.dependencies(), f.captureCommand(workflowScope("first", "current")))
	if err != nil {
		t.Fatal(err)
	}
	// Selected after the capture, so it is never adopted.
	f.choose(t, workflowScope("first", "later"), "chat")
	if got, err := w.Selected(ctx, "first"); err != nil || got != any(current) {
		t.Fatal(got, err)
	}
	issued := func(turnID string) *repo.Operation {
		s := workflowScope("first", turnID)
		return &repo.Operation{Intent: task.Intent{TaskID: "first", Binding: fixtureBinding(), Parent: task.Parent{ThreadID: "parent", TurnID: "parent-turn"},
			Admission: task.AdmissionBinding{OwnerID: s.OwnerID, SessionID: s.SessionID, TaskID: s.TaskID, TaskEpoch: s.TaskEpoch, ParticipantID: s.ParticipantID, TurnID: s.TurnID}}}
	}
	for name, c := range map[string]struct {
		op   *repo.Operation
		want any
	}{"absent": {nil, current}, "earlier": {issued("turn"), earlier}, "current": {issued("current"), current}} {
		f.store.op, f.calls = c.op, nil
		got, err := w.Original(ctx, "first", "operation")
		if err != nil || got != c.want {
			t.Fatal(name, got, err)
		}
		if want := []string{"chat", "store", "operation", "chat", "store"}; !slices.Equal(f.calls, want) {
			t.Fatal(name, "order", f.calls)
		}
	}
	for name, change := range map[string]func(*repo.Operation){
		"task":    func(op *repo.Operation) { op.Intent.TaskID = "another" },
		"binding": func(op *repo.Operation) { op.Intent.Binding.HostID = "another" },
		"parent":  func(op *repo.Operation) { op.Intent.Parent.TurnID = "another" },
	} {
		f.store.op = issued("current")
		change(f.store.op)
		if got, err := w.Original(ctx, "first", "operation"); got != nil || err != wf.ErrWorkflowIdentity {
			t.Fatal(name, got, err)
		}
	}
	for _, turnID := range []string{"foreign", "later"} {
		f.store.op = issued(turnID)
		if got, err := w.Original(ctx, "first", "operation"); got != nil || err != wf.ErrWorkflowIdentity {
			t.Fatal(turnID, "turn's control was adopted", got, err)
		}
	}
	f.store.op, f.store.errs["operation"] = nil, errors.New("disk")
	if got, err := w.Original(ctx, "first", "operation"); got != nil || err != wf.ErrWorkflowUnknown {
		t.Fatal(got, err)
	}
	for _, read := range []func() (any, error){
		func() (any, error) { return w.Original(ctx, "absent", "operation") },
		func() (any, error) { return w.Selected(ctx, "absent") },
	} {
		if got, err := read(); got != nil || err != wf.ErrWorkflowIdentity {
			t.Fatal(got, err)
		}
	}
}

func TestWorkflowResolveRefusesAmbiguousAndForeignAnswers(t *testing.T) {
	ctx := context.Background()
	b := fixtureBinding()
	selection := capability.WorkflowSelection{Provider: string(b.Provider), ProjectID: b.ProjectID, WorkspaceID: b.WorkspaceID, ModelAlias: b.ModelAlias, Effort: b.Effort}
	f := newWorkflowFixture(t)
	w, first, second := f.captured(t)
	// Equal bindings: the last capture answers, which is "first" here.
	if got, err := w.Resolve(ctx, selection); err != nil || got != "answer first/turn" {
		t.Fatal(got, err)
	}
	if want := []string{"chat", "store", "resolve first/turn", "chat", "store"}; !slices.Equal(f.calls, want) {
		t.Fatal("order", f.calls)
	}
	other := b
	other.ConfigDigest = "another"
	first.binding = &other
	if got, err := w.Resolve(ctx, selection); got != nil || err != wf.ErrWorkflowIdentity {
		t.Fatal("foreign binding answered", got, err)
	}
	first.binding = nil
	if got, err := w.Resolve(ctx, selection); got != nil || err != wf.ErrWorkflowIdentity {
		t.Fatal("absent answer accepted", got, err)
	}
	broken := errors.New("facade")
	first.binding, first.err = &b, broken
	if got, err := w.Resolve(ctx, selection); got != nil || err != broken {
		t.Fatal(got, err)
	}
	for name, change := range map[string]func(*capability.WorkflowSelection){
		"provider":  func(s *capability.WorkflowSelection) { s.Provider = "claude" },
		"project":   func(s *capability.WorkflowSelection) { s.ProjectID = "another" },
		"workspace": func(s *capability.WorkflowSelection) { s.WorkspaceID = "another" },
		"alias":     func(s *capability.WorkflowSelection) { s.ModelAlias = "another" },
		"effort":    func(s *capability.WorkflowSelection) { s.Effort = "low" },
	} {
		in := selection
		change(&in)
		f.calls = nil
		if got, err := w.Resolve(ctx, in); got != nil || err != wf.ErrWorkflowIdentity || len(f.calls) != 2 {
			t.Fatal(name, got, err, f.calls)
		}
	}
	// Different captured bindings for one selection are refused unasked.
	held := w.turns["second"]
	held.binding = other
	w.turns["second"] = held
	f.service.tasks["second"].selection = fixtureSelection{binding: other, follows: true}
	second.binding, f.calls = &other, nil
	if got, err := w.Resolve(ctx, selection); got != nil || err != wf.ErrWorkflowIdentity || len(f.calls) != 2 {
		t.Fatal("ambiguous selection was resolved", got, err, f.calls)
	}
}

// dispatchFixture leaves one retained turn whose journal holds the exact pending
// operation the hook is called with.
func dispatchFixture(t *testing.T, action task.Action) (*fixture, *fixtureRoute, task.Intent) {
	t.Helper()
	f := newFixture(t)
	in := f.turn()
	route := f.selected(t, in)
	b := in.Scope
	intent := task.Intent{OperationID: "operation", TaskID: b.TaskID, Action: action, Binding: fixtureBinding(), Parent: in.Parent,
		Admission: task.AdmissionBinding{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID},
		Expected:  task.Reference{ThreadID: "thread", TurnID: "provider-turn"}}
	route.op = &repo.Operation{Intent: intent}
	current := b
	route.current = &current
	route.state = &repo.Snapshot{Pending: intent.OperationID, Task: task.Task{ID: intent.TaskID, Binding: intent.Binding, Parent: intent.Parent, Admission: task.ExecutionAdmission{Binding: intent.Admission, State: task.AdmissionActive}, Run: task.Run{Reference: intent.Expected, Lifecycle: task.Running}}}
	f.calls = nil
	return f, route, intent
}

// The route answers from memory after the parent read, the last wait.
func TestRecheckDispatchOrderEndsWithTheParentRead(t *testing.T) {
	for action, want := range map[task.Action]string{
		task.Create:   "lookup recheck current delegated-parent parent sendable",
		task.Continue: "lookup recheck current delegated-parent parent sendable",
		task.Message:  "lookup read recheck current delegated-parent parent sendable",
	} {
		f, _, intent := dispatchFixture(t, action)
		if err := f.dispatch(context.Background(), intent); err != nil {
			t.Fatal(action, err)
		}
		if f.asked != action {
			t.Fatal(action, "route asked about", f.asked)
		}
		if got := strings.Join(f.calls, " "); got != want {
			t.Fatal(action, "order", got)
		}
	}
}

func TestRecheckDispatchStopsAtTheFirstRefusal(t *testing.T) {
	broken := errors.New("broken")
	cases := []struct {
		name, calls string
		want        error
		change      func(*fixture, *fixtureRoute, *task.Intent)
	}{
		{"closed", "", task.ErrUnavailable, func(f *fixture, _ *fixtureRoute, _ *task.Intent) { f.closed.Store(true) }},
		{"binding", "", task.ErrIdentity, func(_ *fixture, _ *fixtureRoute, i *task.Intent) { i.Binding.Model = "other" }},
		{"parent-identity", "", task.ErrIdentity, func(_ *fixture, _ *fixtureRoute, i *task.Intent) { i.Parent.TurnID = "other" }},
		{"admission", "", task.ErrIdentity, func(_ *fixture, _ *fixtureRoute, i *task.Intent) { i.Admission.TaskID = "other" }},
		{"action", "", task.ErrIdentity, func(_ *fixture, _ *fixtureRoute, i *task.Intent) { i.Action = "cancel" }},
		{"scope", "", task.ErrIdentity, func(_ *fixture, _ *fixtureRoute, i *task.Intent) { i.Admission.TurnID = "other" }},
		{"lookup", "lookup", broken, func(_ *fixture, r *fixtureRoute, _ *task.Intent) { r.errs["lookup"] = broken }},
		{"absent", "lookup", task.ErrUnknown, func(_ *fixture, r *fixtureRoute, _ *task.Intent) { r.op = nil }},
		{"settled", "lookup", task.ErrUnknown, func(_ *fixture, r *fixtureRoute, _ *task.Intent) { r.op.Settled = true }},
		{"changed", "lookup", task.ErrUnknown, func(_ *fixture, _ *fixtureRoute, i *task.Intent) { i.Digest = "other" }},
		{"read", "lookup read", broken, func(_ *fixture, r *fixtureRoute, _ *task.Intent) { r.errs["read"] = broken }},
		{"no-state", "lookup read", task.ErrState, func(_ *fixture, r *fixtureRoute, _ *task.Intent) { r.state = nil }},
		{"pending", "lookup read", task.ErrState, func(_ *fixture, r *fixtureRoute, _ *task.Intent) { r.state.Pending = "other" }},
		{"completed", "lookup read", task.ErrState, func(_ *fixture, r *fixtureRoute, _ *task.Intent) { r.state.Task.Lifecycle = task.Completed }},
		{"cancelling", "lookup read", task.ErrState, func(_ *fixture, r *fixtureRoute, _ *task.Intent) { r.state.Task.CancelRequested = true }},
		{"reference", "lookup read", task.ErrState, func(_ *fixture, r *fixtureRoute, _ *task.Intent) { r.state.Task.Reference.TurnID = "other" }},
		{"revoked", "lookup read", task.ErrState, func(_ *fixture, r *fixtureRoute, _ *task.Intent) {
			r.state.Task.Admission.State = task.AdmissionRevoked
		}},
		{"authority", "lookup read recheck", broken, func(f *fixture, _ *fixtureRoute, _ *task.Intent) { f.authority.recheck = broken }},
		{"route", "lookup read recheck current", broken, func(_ *fixture, r *fixtureRoute, _ *task.Intent) { r.errs["current"] = broken }},
		{"superseded", "lookup read recheck current", task.ErrState, func(_ *fixture, r *fixtureRoute, _ *task.Intent) { r.current.TaskEpoch++ }},
		{"withdrawn", "lookup read recheck current", task.ErrState, func(_ *fixture, r *fixtureRoute, _ *task.Intent) { r.current = nil }},
		{"delegated-parent", "lookup read recheck current delegated-parent", broken, func(f *fixture, _ *fixtureRoute, _ *task.Intent) { f.authority.parent = broken }},
		{"parent", "lookup read recheck current delegated-parent parent", broken, func(f *fixture, _ *fixtureRoute, _ *task.Intent) { f.parentErr = broken }},
		{"closed-last", "lookup read recheck current delegated-parent parent", task.ErrUnavailable, func(f *fixture, _ *fixtureRoute, _ *task.Intent) {
			f.onParent = func() { f.closed.Store(true) }
		}},
		{"route-unsendable", "lookup read recheck current delegated-parent parent sendable", broken, func(_ *fixture, r *fixtureRoute, _ *task.Intent) { r.errs["sendable"] = broken }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, route, intent := dispatchFixture(t, task.Message)
			c.change(f, route, &intent)
			if err := f.dispatch(context.Background(), intent); err != c.want {
				t.Fatal(err, "want", c.want)
			}
			if got := strings.Join(f.calls, " "); got != c.calls {
				t.Fatal("order", got)
			}
		})
	}
}

func wantFailure(t *testing.T, err error, code string) {
	t.Helper()
	var failure *Failure
	if !errors.As(err, &failure) || failure.Code != code || err.Error() != code {
		t.Fatalf("failure %v, want %s", err, code)
	}
}

func TestRuntimeFailureCodesStayExact(t *testing.T) {
	for _, c := range []struct {
		err  error
		code string
	}{
		{task.ErrInvalid, "TASK_RUNTIME_INPUT_INVALID"},
		{task.ErrIdentity, "TASK_RUNTIME_IDENTITY_MISMATCH"},
		{task.ErrUnknown, "TASK_RUNTIME_OUTCOME_UNKNOWN"},
		{task.ErrUnsupported, "TASK_RUNTIME_CAPABILITY_UNAVAILABLE"},
		{task.ErrState, "TASK_RUNTIME_UNAVAILABLE"},
		{errors.New("private"), "TASK_RUNTIME_UNAVAILABLE"},
		{errors.Join(errors.New("private"), task.ErrUnknown), "TASK_RUNTIME_OUTCOME_UNKNOWN"},
	} {
		wantFailure(t, RuntimeFailure(c.err), c.code)
	}
}

func TestRefuseIsTheCompositionRefusal(t *testing.T) {
	wantFailure(t, Refuse("TASK_RUNTIME_UNAVAILABLE"), "TASK_RUNTIME_UNAVAILABLE")
}

// Every code but the unknown outcome is a plain refusal.
func TestAFailureSaysWhetherItIsAPlainRefusal(t *testing.T) {
	for _, c := range []struct {
		err  error
		want bool
	}{
		{RuntimeFailure(task.ErrUnavailable), true},
		{RuntimeFailure(task.ErrIdentity), true},
		{Refuse("TASK_RUNTIME_INPUT_INVALID"), true},
		{RuntimeFailure(task.ErrUnknown), false},
	} {
		refusal, ok := c.err.(interface{ Refused() bool })
		if !ok || refusal.Refused() != c.want {
			t.Fatal(c.err, "told", !c.want)
		}
	}
}

func TestHeldReadsOnlyAPresentHolder(t *testing.T) {
	type holder struct{ value *int }
	value := 1
	read := func(h *holder) *int { return h.value }
	if Held(&holder{&value}, read) != &value || Held(nil, read) != nil {
		t.Fatal("holder was not read, or an absent one was")
	}
}

type fixtureRegistry struct {
	peer  wire.Context
	owner string
}

func (r *fixtureRegistry) Peer() wire.Context { return r.peer }
func (r *fixtureRegistry) Owner() string      { return r.owner }

var registryPeer = wire.Context{ProfileId: "profile", BackendGeneration: "backend"}

// joined judges as composition does.
func joined(peer wire.Context, owner string, chat Registry[wire.Context]) bool {
	return Bound(peer, owner, chat, Judges[wire.Context]{Peer: func(p wire.Context) error { return envelope.ValidateValue("Context", p) }, Owner: envelope.ValidID,
		Missing: func(v any) bool { return v == nil || reflect.ValueOf(v).IsNil() }})
}

func TestBoundNeedsOnePeerOwnerAndRegistry(t *testing.T) {
	registry := &fixtureRegistry{registryPeer, "owner"}
	if !joined(registryPeer, "owner", registry) {
		t.Fatal("one backend refused")
	}
	var typed *fixtureRegistry
	other := registryPeer
	other.BackendGeneration = "restarted"
	for name, got := range map[string]bool{
		"context": joined(wire.Context{}, "owner", &fixtureRegistry{wire.Context{}, "owner"}),
		"owner":   joined(registryPeer, "", &fixtureRegistry{registryPeer, ""}),
		"absent":  joined(registryPeer, "owner", nil),
		"typed":   joined(registryPeer, "owner", typed),
		"peer":    joined(other, "owner", registry),
		"other":   joined(registryPeer, "another", registry),
	} {
		if got {
			t.Fatal("unjoined identity accepted", name)
		}
	}
}

func TestAuthorityIsWithdrawnAroundEveryDelegatedCall(t *testing.T) {
	ctx := context.Background()
	calls := map[string]func(authority) error{
		"resolve": func(a authority) error {
			b, err := a.Resolve(ctx, task.Selection{})
			if err != nil && b != (task.Binding{}) {
				return errors.New("withdrawn resolution disclosed a binding")
			}
			return err
		},
		"recheck": func(a authority) error { return a.Recheck(ctx, fixtureBinding()) },
		"parent":  func(a authority) error { return a.RecheckParent(ctx, task.Parent{}) },
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.authority.resolvedValue = fixtureBinding()
			guarded := authority{profile: f.service, delegate: f.authority, parent: &fixtureParent{f}}
			if err := call(guarded); err != nil {
				t.Fatal(err)
			}
			broken := errors.New("broken")
			f.authority.resolve, f.authority.recheck, f.authority.parent = broken, broken, broken
			if err := call(guarded); err != broken {
				t.Fatal("delegate refusal replaced", err)
			}
			f.authority.resolve, f.authority.recheck, f.authority.parent = nil, nil, nil
			f.authority.after = func() { f.closed.Store(true) }
			if err := call(guarded); err != task.ErrUnavailable {
				t.Fatal("late close ignored", err)
			}
			f.calls = nil
			if err := call(guarded); err != task.ErrUnavailable || len(f.calls) != 0 {
				t.Fatal("closed lifetime reached the delegate", err, f.calls)
			}
		})
	}
}

type evidenceClient struct {
	*fixtureClient
	read func(task.Binding, task.Reference) (task.TurnEvidence, error)
}

func (c *evidenceClient) Evidence(_ context.Context, b task.Binding, at task.Reference) (task.TurnEvidence, error) {
	return c.read(b, at)
}

func TestEvidenceIsReadOverAClientOfItsOwnAndClosed(t *testing.T) {
	f := newHandoffFixture(t)
	at := task.Reference{ThreadID: "thread", TurnID: "provider-turn"}
	want := task.TurnEvidence{Reference: at, CommandCount: 1}
	f.open = func(client clientport.ProfileClient) (clientport.ProfileClient, error) {
		return &evidenceClient{fixtureClient: client.(*fixtureClient), read: func(b task.Binding, got task.Reference) (task.TurnEvidence, error) {
			if b != fixtureBinding() || got != at || len(f.service.clients) != 1 {
				t.Error("not the asked turn, or a read Close does not know of", b, got, len(f.service.clients))
			}
			if err := f.dispatch(context.Background(), task.Intent{}); !errors.Is(err, task.ErrUnsupported) {
				t.Error("a reading client may send", err)
			}
			return want, nil
		}}, nil
	}
	for opened := 1; opened <= 2; opened++ {
		got, err := f.handoff.Evidence(context.Background(), f.scope("task"), at)
		if err != nil || !reflect.DeepEqual(got, want) || len(f.opened) != opened || f.opened[opened-1].closes != 1 || len(f.service.clients) != 0 {
			t.Fatal(got, err, len(f.opened), len(f.service.clients))
		}
	}
}

func TestEvidenceRefusesAnotherScopeAndAClosedLifetime(t *testing.T) {
	at := task.Reference{ThreadID: "thread", TurnID: "provider-turn"}
	f := newHandoffFixture(t)
	other := f.scope("task")
	other.Turn.OwnerID = "another"
	if _, err := f.handoff.Evidence(context.Background(), other, at); !errors.Is(err, task.ErrIdentity) || len(f.opened) != 0 {
		t.Fatal("another owner's turn", err, len(f.opened))
	}
	f.closed.Store(true)
	if _, err := f.handoff.Evidence(context.Background(), f.scope("task"), at); !errors.Is(err, task.ErrUnavailable) || len(f.opened) != 0 {
		t.Fatal("a closed lifetime", err, len(f.opened))
	}
}

// Evidence has one place, beside the turnstile: a second read is given up at once
// and opens nothing.
func TestOneEvidenceReadAtATime(t *testing.T) {
	at := task.Reference{ThreadID: "thread", TurnID: "provider-turn"}
	f := newHandoffFixture(t)
	reading, release := make(chan struct{}), make(chan struct{})
	var reads atomic.Int32
	f.open = func(client clientport.ProfileClient) (clientport.ProfileClient, error) {
		return &evidenceClient{fixtureClient: client.(*fixtureClient), read: func(task.Binding, task.Reference) (task.TurnEvidence, error) {
			if reads.Add(1) == 1 {
				close(reading)
				<-release
			}
			return task.TurnEvidence{}, nil
		}}, nil
	}
	done := make(chan error, 1)
	go func() {
		_, err := f.handoff.Evidence(context.Background(), f.scope("task"), at)
		done <- err
	}()
	<-reading
	_, second := f.handoff.Evidence(context.Background(), f.scope("task"), at)
	free := f.handoff.TryHold(context.Background())
	close(release)
	if first := <-done; first != nil || !errors.Is(second, task.ErrUnavailable) || free == nil || reads.Load() != 1 {
		t.Fatal(first, second, free == nil, reads.Load())
	}
	free()
	if _, err := f.handoff.Evidence(context.Background(), f.scope("task"), at); err != nil || len(f.opened) != 2 {
		t.Fatal("the place was not given back", err, len(f.opened))
	}
}

// A client that does not close keeps the place, so such clients do not pile up.
func TestAnEvidenceClientThatDoesNotCloseIsTheLast(t *testing.T) {
	at := task.Reference{ThreadID: "thread", TurnID: "provider-turn"}
	f := newHandoffFixture(t)
	f.open = func(client clientport.ProfileClient) (clientport.ProfileClient, error) {
		opened := client.(*fixtureClient)
		opened.err = task.ErrUnknown
		return &evidenceClient{fixtureClient: opened, read: func(task.Binding, task.Reference) (task.TurnEvidence, error) {
			return task.TurnEvidence{CommandCount: 1}, nil
		}}, nil
	}
	if got, err := f.handoff.Evidence(context.Background(), f.scope("task"), at); err != nil || got.CommandCount != 1 {
		t.Fatal("what was read is no less read", got, err)
	}
	if _, err := f.handoff.Evidence(context.Background(), f.scope("task"), at); !errors.Is(err, task.ErrUnavailable) || len(f.opened) != 1 || len(f.service.clients) != 1 {
		t.Fatal("another client beside one that did not close", err, len(f.opened), len(f.service.clients))
	}
	if _, err := f.service.Close(context.Background(), CloseCommand{}); !errors.Is(err, task.ErrUnknown) || f.opened[0].closes != 1 {
		t.Fatal("unknown cleanup was lost or repeated", err, f.opened[0].closes)
	}
}

type fixtureReader struct{}

func (fixtureReader) ReadSelected(context.Context, bool) (*codex.SelectedThread, error) {
	return nil, nil
}

func readsFixture(t *testing.T, published bool) (*fixture, *fixtureSource, *Reads) {
	t.Helper()
	f, source := claimFixture(t)
	reads := &Reads{Published: published,
		Open: func() (*Service, func(store.SelectedScratch) Read, error) {
			f.log("open")
			return f.service, func(root store.SelectedScratch) Read {
				f.log("claim " + root.Path)
				return Read{Lifetime: f.service, Origin: ownOrigin, Source: source}
			}, nil
		},
		Port: func(claimed any) clientport.SelectedReader {
			if claimed == nil {
				return nil
			}
			return fixtureReader{}
		},
	}
	return f, source, reads
}

func TestReadsOpenNothingWithoutAPublication(t *testing.T) {
	ctx := context.Background()
	f, _, reads := readsFixture(t, false)
	if source, err := reads.OpenSelected(ctx); source != nil || err != task.ErrUnavailable || len(f.calls) != 0 {
		t.Fatal(source, err, f.calls)
	}
	broken := errors.New("broken")
	reads.Published = true
	reads.Open = func() (*Service, func(store.SelectedScratch) Read, error) { return nil, nil, broken }
	if source, err := reads.OpenSelected(ctx); source != nil || err != broken {
		t.Fatal("absent lifetime was retained", source, err)
	}
	// A lifetime returned beside an error is retained so that it gets closed.
	reads.Open = func() (*Service, func(store.SelectedScratch) Read, error) { return f.service, nil, broken }
	source, err := reads.OpenSelected(ctx)
	if source == nil || err != broken {
		t.Fatal("opened lifetime was dropped", source, err)
	}
	if err = source.Close(ctx); err != nil || !slices.Equal(f.events, []string{"journal"}) {
		t.Fatal(err, f.events)
	}
}

func TestReadsClaimOneReadOverTheSelectedScratch(t *testing.T) {
	ctx := context.Background()
	f, source, reads := readsFixture(t, true)
	opened, err := reads.OpenSelected(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		out, err := opened.Select(ctx, store.SelectedScratch{Path: "/scratch"})
		if err != nil || out.Reader == nil || out.Unattempted {
			t.Fatal(out, err)
		}
	}
	if len(f.opened) != 1 || source.calls != 1 || !slices.Contains(f.calls, "claim /scratch") {
		t.Fatal("read was claimed twice or over another scratch", f.calls)
	}
	if err = opened.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

// Only an unavailable refusal that preceded every client attempt says so.
func TestReadsSayWhetherAClientWasAttempted(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		seal        error
		reader      error
		want        error
		unattempted bool
	}{
		"before":  {seal: task.ErrUnavailable, want: task.ErrUnavailable, unattempted: true},
		"unknown": {seal: task.ErrUnknown, want: task.ErrUnknown},
		"after":   {reader: errors.New("broken"), want: task.ErrUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			_, source, reads := readsFixture(t, true)
			source.sealErr, source.reader = c.seal, c.reader
			opened, err := reads.OpenSelected(ctx)
			if err != nil {
				t.Fatal(err)
			}
			out, err := opened.Select(ctx, store.SelectedScratch{})
			if err != c.want || out.Reader != nil || out.Unattempted != c.unattempted {
				t.Fatal(out, err)
			}
		})
	}
}

// handoffFixture is a lifetime whose turns do what the test scripts.
type handoffFixture struct {
	*fixture
	handoff *Handoff
	apply   func(context.Context, capability.HandoffEffect) (task.Receipt, error)
	built   []clientport.ProfileClient
	effects []bool
	caller  error
}

type handoffTurn struct {
	capability.HandoffTurn
	f *handoffFixture
}

func (t handoffTurn) Apply(ctx context.Context, effect capability.HandoffEffect) (task.Receipt, error) {
	return t.f.apply(ctx, effect)
}

func newHandoffFixture(t *testing.T) *handoffFixture {
	t.Helper()
	f := &handoffFixture{fixture: newFixture(t)}
	f.apply = func(context.Context, capability.HandoffEffect) (task.Receipt, error) {
		return task.Receipt{State: task.Known}, nil
	}
	handoff, err := NewHandoff(f.service, func(_ repo.SelectedJournal, over clientport.ProfileClient, _ peer.Authority, effects bool) (capability.HandoffTurn, error) {
		f.built, f.effects = append(f.built, over), append(f.effects, effects)
		return handoffTurn{f: f}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	f.handoff = handoff
	return f
}

func (f *handoffFixture) scope(id string) capability.HandoffScope {
	return capability.HandoffScope{
		Turn: task.CurrentBinding{OwnerID: "owner", SessionID: "session", TaskID: id, TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn"},
		Grant: &capability.HandoffGrant{Origin: codex.ProfileOrigin{ProfileID: "profile", BackendGeneration: "generation", OwnerID: "owner"},
			Selection: fixtureSelection{binding: fixtureBinding()}, Authority: f.authority, See: true, Control: true},
	}
}

func (f *handoffFixture) claim(t *testing.T, operation string) func() {
	t.Helper()
	release, err := f.handoff.Claim(operation, func(context.Context) error { f.log("caller"); return f.caller })
	if err != nil {
		t.Fatal(err)
	}
	return release
}

// run dispatches one claimed effect.
func (f *handoffFixture) run(t *testing.T, scope capability.HandoffScope, action task.Action) (task.Receipt, error) {
	t.Helper()
	defer f.claim(t, "operation")()
	return f.handoff.Dispatch(context.Background(), scope, capability.HandoffEffect{Action: action, OperationID: "operation", TaskID: scope.Turn.TaskID})
}

// stop dispatches one claimed stop of exactly this turn.
func (f *handoffFixture) stop(t *testing.T, scope capability.HandoffScope, turn task.Reference) (task.Receipt, error) {
	t.Helper()
	defer f.claim(t, "operation")()
	return f.handoff.Dispatch(context.Background(), scope, capability.HandoffEffect{Action: task.Cancel, OperationID: "operation", TaskID: scope.Turn.TaskID, Expected: turn})
}

// boundary calls the client's hook from inside a dispatch, where the client
// stands before its first byte.
func (f *handoffFixture) boundary(t *testing.T, action task.Action, change func(*fixtureRoute, *task.Intent)) error {
	t.Helper()
	scope := f.scope("task")
	b := scope.Turn
	intent := task.Intent{OperationID: "operation", TaskID: b.TaskID, Action: action, Binding: fixtureBinding(), Admission: task.AdmissionBinding{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID}}
	if action != task.Create {
		intent.Expected = task.Reference{ThreadID: "thread", TurnID: "provider-turn"}
	}
	state := task.AdmissionActive
	if action == task.Cancel {
		intent.ExactDispatchID, state = "dispatch", task.AdmissionRevoked
	}
	var refused error
	f.apply = func(ctx context.Context, _ capability.HandoffEffect) (task.Receipt, error) {
		route := f.routes[len(f.routes)-1]
		op, current := repo.Operation{Intent: intent}, b
		route.op, route.current = &op, &current
		route.state = &repo.Snapshot{Pending: intent.OperationID, Task: task.Task{ID: intent.TaskID, Binding: intent.Binding, Admission: task.ExecutionAdmission{Binding: intent.Admission, State: state}, Run: task.Run{DispatchID: "dispatch", Reference: intent.Expected, Lifecycle: task.Running}}}
		if change != nil {
			change(route, &intent)
		}
		f.calls = nil
		refused = f.dispatch(ctx, intent)
		return task.Receipt{State: task.Known}, nil
	}
	if _, err := f.run(t, scope, action); err != nil {
		t.Fatal(err)
	}
	return refused
}

// The caller of a task without a Chat turn is asked where the parent of a Chat
// task is, last before the route answers from memory. A stop has already
// revoked the admission that WithCurrent would ask for.
func TestRecheckDispatchAsksTheCallerOfAParentlessTaskLast(t *testing.T) {
	for action, want := range map[task.Action]string{
		task.Create:   "lookup recheck caller current caller sendable",
		task.Continue: "lookup recheck caller current caller sendable",
		task.Message:  "lookup read recheck caller current caller sendable",
		task.Cancel:   "lookup read recheck caller caller sendable",
	} {
		f := newHandoffFixture(t)
		if err := f.boundary(t, action, nil); err != nil {
			t.Fatal(action, err)
		}
		if got := strings.Join(f.calls, " "); got != want || f.asked != action {
			t.Fatal(action, "order", got, f.asked)
		}
	}
}

// Stall the last caller read while another operation takes the lifetime gate.
// Neither a refusal nor an allowed write should need the gate to finish.
func TestDispatchFinishesWithTheProfileGateHeld(t *testing.T) {
	for _, cut := range []string{"caller", "journal", "allowed"} {
		t.Run(cut, func(t *testing.T) {
			f := newHandoffFixture(t)
			writes := 0
			err := f.boundary(t, task.Create, func(route *fixtureRoute, _ *task.Intent) {
				checking, resume := make(chan struct{}), make(chan struct{})
				checks := 0
				f.service.callers["operation"] = func(context.Context) error {
					checks++
					if checks == 2 {
						close(checking)
						<-resume
					}
					return f.caller
				}
				dispatch := f.dispatch
				f.dispatch = func(ctx context.Context, intent task.Intent) error {
					// Use a separate gate so the fixture can still log port calls.
					var gate sync.Mutex
					f.service.d.Gate = &gate
					done := make(chan error, 1)
					go func() { done <- dispatch(ctx, intent) }()
					select {
					case <-checking:
					case err := <-done:
						t.Fatalf("missed the final caller check: %v", err)
					}
					gate.Lock()
					switch cut {
					case "caller":
						f.caller = task.ErrUnavailable
					case "journal":
						route.errs["sendable"] = task.ErrUnavailable
					}
					close(resume)
					select {
					case err := <-done:
						gate.Unlock()
						if err == nil {
							writes++
						}
						return err
					case <-time.After(2 * time.Second):
						gate.Unlock()
						t.Error("dispatch waited on the profile gate after the caller check")
						return <-done
					}
				}
			})
			if cut == "allowed" {
				if err != nil || writes != 1 {
					t.Fatal(err, writes)
				}
			} else if err != task.ErrUnavailable || writes != 0 {
				t.Fatal(err, writes)
			}
		})
	}
}

func TestChatDispatchNeverTakesTheProfileGateAfterTheParentRead(t *testing.T) {
	f, _, intent := dispatchFixture(t, task.Create)
	var gate sync.Mutex
	f.service.d.Gate = &gate
	parent := make(chan struct{})
	f.onParent = func() {
		gate.Lock()
		close(parent)
	}
	done := make(chan error, 1)
	go func() { done <- f.dispatch(context.Background(), intent) }()
	select {
	case <-parent:
		defer gate.Unlock()
	case err := <-done:
		t.Fatal("parent check skipped", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Chat dispatch waited for the lifetime gate")
	}
}

func TestEachPhysicalWriteChecksTheCallerEvenAfterTheFirstPassed(t *testing.T) {
	f := newHandoffFixture(t)
	err := f.boundary(t, task.Create, func(_ *fixtureRoute, _ *task.Intent) {
		dispatch := f.dispatch
		f.dispatch = func(ctx context.Context, intent task.Intent) error {
			if err := dispatch(ctx, intent); err != nil {
				t.Fatal(err)
			}
			if f.service.unsent(intent.TaskID, intent.OperationID) {
				t.Fatal("first write not recorded")
			}
			f.caller = task.ErrUnavailable
			return dispatch(ctx, intent)
		}
	})
	if err != task.ErrUnavailable || strings.Count(strings.Join(f.calls, " "), "sendable") != 1 {
		t.Fatal(err, f.calls)
	}
}

func TestRecheckDispatchOfAParentlessTaskRefuses(t *testing.T) {
	broken := errors.New("broken")
	for name, c := range map[string]struct {
		want   error
		change func(*handoffFixture, *fixtureRoute, *task.Intent)
	}{
		"caller-withdrawn": {broken, func(f *handoffFixture, _ *fixtureRoute, _ *task.Intent) { f.caller = broken }},
		"caller-missing": {task.ErrUnavailable, func(f *handoffFixture, _ *fixtureRoute, _ *task.Intent) {
			delete(f.service.callers, "operation")
		}},
		"grant-withdrawn": {broken, func(f *handoffFixture, _ *fixtureRoute, _ *task.Intent) { f.authority.recheck = broken }},
		"foreign-parent": {task.ErrIdentity, func(_ *handoffFixture, _ *fixtureRoute, i *task.Intent) {
			i.Parent = task.Parent{ThreadID: "a", TurnID: "b"}
		}},
		"not-pending":    {task.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.state.Pending = "other" }},
		"ended":          {task.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.state.Task.Lifecycle = task.Completed }},
		"other-turn":     {task.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.state.Task.Reference.TurnID = "other" }},
		"other-dispatch": {task.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.state.Task.DispatchID = "other" }},
		"still-active": {task.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) {
			r.state.Task.Admission.State = task.AdmissionActive
		}},
		"unsendable": {broken, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.errs["sendable"] = broken }},
	} {
		t.Run(name, func(t *testing.T) {
			f := newHandoffFixture(t)
			if err := f.boundary(t, task.Cancel, func(r *fixtureRoute, i *task.Intent) { c.change(f, r, i) }); err != c.want {
				t.Fatal(err, "want", c.want)
			}
		})
	}
}

func TestClaimHoldsAnOperationForOneCall(t *testing.T) {
	f := newHandoffFixture(t)
	release := f.claim(t, "operation")
	if again, err := f.handoff.Claim("operation", func(context.Context) error { return nil }); again != nil || err != capability.ErrHandoffHeld {
		t.Fatal("claimed twice", err)
	}
	f.claim(t, "other")()
	if !f.handoff.Claimed("operation") || f.handoff.Claimed("other") {
		t.Fatal("claim of the wrong operation")
	}
	release()
	f.claim(t, "operation")()
	for name, refused := range map[string]func() (func(), error){
		"caller": func() (func(), error) { return f.handoff.Claim("operation", nil) },
		"id":     func() (func(), error) { return f.handoff.Claim("", func(context.Context) error { return nil }) },
		"closed": func() (func(), error) {
			f.closed.Store(true)
			return f.handoff.Claim("operation", func(context.Context) error { return nil })
		},
	} {
		if name == "closed" {
			defer f.closed.Store(false)
		}
		if release, err := refused(); release != nil || err == nil {
			t.Fatal(name, "claimed")
		}
	}
}

func TestHoldLetsOneInAndGivesUpWithItsCall(t *testing.T) {
	f := newHandoffFixture(t)
	release, err := f.handoff.Hold(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if f.handoff.TryHold(ctx) != nil {
		t.Fatal("entered beside another without a wait")
	}
	waited := make(chan error, 1)
	go func() { _, err := f.handoff.Hold(ctx); waited <- err }()
	cancel()
	if err := <-waited; err != task.ErrUnavailable {
		t.Fatal("entered beside another", err)
	}
	release()
	if release = f.handoff.TryHold(context.Background()); release == nil {
		t.Fatal("still held after the release")
	}
	release()
	if release, err = f.handoff.Hold(context.Background()); err != nil {
		t.Fatal(err)
	}
	release()
}

func TestDispatchNeedsItsClaimGrantAndLifetime(t *testing.T) {
	for name, change := range map[string]func(*handoffFixture, *capability.HandoffScope){
		"control": func(_ *handoffFixture, in *capability.HandoffScope) { in.Grant.Control = false },
		"origin":  func(_ *handoffFixture, in *capability.HandoffScope) { in.Grant.Origin.BackendGeneration = "other" },
		"owner":   func(_ *handoffFixture, in *capability.HandoffScope) { in.Turn.OwnerID = "other" },
		"grant":   func(_ *handoffFixture, in *capability.HandoffScope) { in.Grant = nil },
		"journal": func(f *handoffFixture, _ *capability.HandoffScope) { f.unreadable = true },
	} {
		f := newHandoffFixture(t)
		scope := f.scope("task")
		change(f, &scope)
		if _, err := f.run(t, scope, task.Create); err == nil || len(f.opened) != 0 || len(f.built) != 0 {
			t.Fatal(name, "reached a client", err)
		}
	}
	f := newHandoffFixture(t)
	if _, err := f.handoff.Dispatch(context.Background(), f.scope("task"), capability.HandoffEffect{Action: task.Create, OperationID: "operation", TaskID: "task"}); err != task.ErrUnavailable || len(f.opened) != 0 {
		t.Fatal("dispatched without a claim", err)
	}
}

func TestDispatchKeepsTheClientOfATaskUntilTheGrantIsRenewed(t *testing.T) {
	f := newHandoffFixture(t)
	scope := f.scope("task")
	for range 2 {
		if _, err := f.run(t, scope, task.Create); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.opened) != 1 || f.owners != 1 {
		t.Fatal("a second client or owner for one task", len(f.opened), f.owners)
	}
	// The same project and policy under a new approval: a new client, one owner.
	scope.Grant.Selection = fixtureSelection{binding: fixtureBinding(), socket: "renewed"}
	if _, err := f.run(t, scope, task.Message); err != nil {
		t.Fatal(err)
	}
	if len(f.opened) != 2 || f.opened[0].closes != 1 || f.opened[1].closes != 0 || f.owners != 1 || f.built[2] != clientport.ProfileClient(f.opened[1]) {
		t.Fatal("renewal did not replace the client", len(f.opened))
	}
	foreign := fixtureBinding()
	foreign.ConfigDigest = strings.Repeat("b", 64)
	scope.Grant.Selection = fixtureSelection{binding: foreign}
	if _, err := f.run(t, scope, task.Message); err != task.ErrIdentity || len(f.opened) != 2 {
		t.Fatal("another binding took the task", err)
	}
	// One task at a time is active, so the next one retires the client before it.
	if _, err := f.run(t, f.scope("next"), task.Create); err != nil || f.opened[1].closes != 1 || len(f.retained(t).Clients) != 1 {
		t.Fatal("an idle client stayed", err)
	}
}

func TestAClientThatDoesNotCloseHoldsBackNoEffect(t *testing.T) {
	for _, next := range []string{"task", "another"} {
		f := newHandoffFixture(t)
		if _, err := f.run(t, f.scope("task"), task.Create); err != nil {
			t.Fatal(err)
		}
		f.opened[0].err = errors.New("does not close")
		scope := f.scope(next)
		scope.Grant.Selection = fixtureSelection{binding: fixtureBinding(), socket: "renewed"}
		if _, err := f.run(t, scope, task.Continue); err != nil || len(f.opened) != 2 || f.built[1] != clientport.ProfileClient(f.opened[1]) {
			t.Fatal(next, "is held back", err)
		}
		if _, kept := f.service.clients[f.opened[0]]; !kept {
			t.Fatal("Close would not hear of the client")
		}
	}
}

// The turn reports events after its effect has ended. They ask the grant, and
// nobody who is gone.
func TestTheAuthorityOfATurnOutlivesTheCallThatStartedIt(t *testing.T) {
	f := newHandoffFixture(t)
	var given peer.Authority
	handoff, err := NewHandoff(f.service, func(_ repo.SelectedJournal, _ clientport.ProfileClient, authority peer.Authority, _ bool) (capability.HandoffTurn, error) {
		given = authority
		return handoffTurn{f: f}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	f.handoff = handoff
	f.apply = func(ctx context.Context, _ capability.HandoffEffect) (task.Receipt, error) {
		f.caller = task.ErrState
		if err := given.Recheck(ctx, fixtureBinding()); err != task.ErrState {
			t.Error("the caller of a running effect is not asked", err)
		}
		return task.Receipt{State: task.Known}, nil
	}
	if _, err := f.run(t, f.scope("task"), task.Create); err != nil {
		t.Fatal(err)
	}
	if err := given.Recheck(context.Background(), fixtureBinding()); err != nil {
		t.Fatal("an ended effect still asks its caller", err)
	}
	if err := given.RecheckParent(context.Background(), task.Parent{}); err != task.ErrUnavailable {
		t.Fatal("the write boundary takes an ended effect", err)
	}
	f.authority.recheck = task.ErrIdentity
	if err := given.Recheck(context.Background(), fixtureBinding()); err != task.ErrIdentity {
		t.Fatal("a withdrawn grant holds", err)
	}
}

// Its client takes no further effect, and nothing about the task needs it. That no
// other effect is sent meanwhile is held by the journal, which Dispatch asks.
func TestAnUnknownOutcomeCostsTheClient(t *testing.T) {
	for name, uncertain := range map[string]func(*handoffFixture){
		"pending":    func(f *handoffFixture) { f.found = &repo.Operation{} },
		"unreadable": func(f *handoffFixture) { f.lookupErr = task.ErrUnknown },
	} {
		t.Run(name, func(t *testing.T) {
			f := newHandoffFixture(t)
			uncertain(f)
			applied := 0
			f.apply = func(context.Context, capability.HandoffEffect) (task.Receipt, error) {
				applied++
				return task.Receipt{State: task.Uncertain}, nil
			}
			receipt, err := f.run(t, f.scope("task"), task.Cancel)
			if name == "pending" && (err != nil || receipt.State != task.Uncertain) || name == "unreadable" && err != task.ErrUnknown {
				t.Fatal("outcome changed", receipt, err)
			}
			if applied != 1 || len(f.opened) != 1 || f.opened[0].closes != 1 {
				t.Fatal("sent again, or the client stayed", applied, len(f.opened))
			}
			if got := f.retained(t); got.Tasks != 1 || len(got.Clients) != 0 {
				t.Fatal("the owner of the task was dropped", got)
			}
		})
	}
}

// A turn must be stoppable when the client that runs it is lost. Only a stop that
// the journal has not stored is tried again, and only once.
func TestAStopNeedsNoClientThatWorkedBefore(t *testing.T) {
	for _, c := range []struct {
		action  task.Action
		repairs bool
		clients int
	}{{task.Cancel, true, 2}, {task.Cancel, false, 2}, {task.Message, true, 1}} {
		f := newHandoffFixture(t)
		if _, err := f.run(t, f.scope("task"), task.Create); err != nil {
			t.Fatal(err)
		}
		applied := 0
		f.apply = func(context.Context, capability.HandoffEffect) (task.Receipt, error) {
			if applied++; applied == 2 && c.repairs {
				return task.Receipt{State: task.Known}, nil
			}
			return task.Receipt{}, task.ErrUnknown
		}
		_, err := f.run(t, f.scope("task"), c.action)
		if (err == nil) != (c.clients == 2 && c.repairs) || applied != c.clients || len(f.opened) != c.clients || f.opened[0].closes != 1 {
			t.Fatal(c, err, applied, len(f.opened))
		}
	}
	// The first client of a task is fresh already.
	f := newHandoffFixture(t)
	f.apply = func(context.Context, capability.HandoffEffect) (task.Receipt, error) {
		return task.Receipt{}, task.ErrUnknown
	}
	if _, err := f.run(t, f.scope("task"), task.Cancel); err != task.ErrUnavailable || len(f.opened) != 1 {
		t.Fatal(err, len(f.opened))
	}
}

// A failure with nothing in the journal is a refusal, whatever the client called
// it, and the client that failed is not asked again.
func TestDispatchForgetsAnEffectThatNeverReachedTheJournal(t *testing.T) {
	f := newHandoffFixture(t)
	f.apply = func(context.Context, capability.HandoffEffect) (task.Receipt, error) {
		return task.Receipt{}, task.ErrUnknown
	}
	for n := range 3 {
		if _, err := f.run(t, f.scope("task"), task.Create); err != task.ErrUnavailable {
			t.Fatal(err)
		}
		if got := f.retained(t); got.Tasks != 0 || got.Routes != 0 || len(got.Clients) != 0 || f.opened[n].closes != 1 {
			t.Fatal("a refused create was retained", got)
		}
	}
	f.apply = func(context.Context, capability.HandoffEffect) (task.Receipt, error) {
		return task.Receipt{}, task.ErrUnsupported
	}
	if _, err := f.run(t, f.scope("task"), task.Message); err != task.ErrUnsupported {
		t.Fatal("refusal replaced", err)
	}
	if got := f.retained(t); got.Tasks != 1 || len(got.Clients) != 0 {
		t.Fatal("the owner of a running task was dropped", got)
	}
}

// A refused continue leaves no route, and its epoch is not used again: it may
// have closed it.
func TestARefusedContinueLeavesNoRoute(t *testing.T) {
	f := newHandoffFixture(t)
	if _, err := f.run(t, f.scope("task"), task.Create); err != nil {
		t.Fatal(err)
	}
	f.apply = func(context.Context, capability.HandoffEffect) (task.Receipt, error) {
		return task.Receipt{}, task.ErrState
	}
	scope := f.scope("task")
	scope.Turn.TaskEpoch = 2
	used := map[uint64]bool{}
	for range 3 {
		if _, err := f.run(t, scope, task.Continue); err != task.ErrState {
			t.Fatal(err)
		}
		epoch := f.routes[len(f.routes)-1].scope.TaskEpoch
		if got := f.retained(t); got.Tasks != 1 || got.Routes != 1 || used[epoch] || epoch < 2 {
			t.Fatal("a refused continue was retained, or its epoch used twice", got, epoch)
		}
		used[epoch] = true
	}
	// A control has the route of its turn, which may be read right now.
	if _, err := f.run(t, f.scope("task"), task.Message); err != task.ErrState || f.retained(t).Routes != 1 {
		t.Fatal("a refused message took the route of the turn", err)
	}
}

// Farol let nothing be sent, and the client that was refused sends no more.
func TestAnEffectThatWasNotSentCostsItsClient(t *testing.T) {
	f := newHandoffFixture(t)
	receipt := task.Receipt{State: task.Rejected, Code: task.NotSent}
	f.found = &repo.Operation{Receipt: receipt, Settled: true}
	f.apply = func(context.Context, capability.HandoffEffect) (task.Receipt, error) { return receipt, nil }
	if got, err := f.run(t, f.scope("task"), task.Create); err != nil || got != receipt || f.opened[0].closes != 1 || f.retained(t).Tasks != 1 {
		t.Fatal(got, err)
	}
}

// What refused a stop may be held by the client, which would refuse every press. A
// message that was refused leaves the client of the running turn alone.
func TestAStopThatWasRefusedCostsItsClient(t *testing.T) {
	for action, closes := range map[task.Action]int{task.Cancel: 1, task.Message: 0} {
		f := newHandoffFixture(t)
		receipt := task.Receipt{State: task.Rejected, Code: "CODEX_OPERATION_CAPACITY"}
		f.found = &repo.Operation{Receipt: receipt, Settled: true}
		applied := 0
		f.apply = func(context.Context, capability.HandoffEffect) (task.Receipt, error) { applied++; return receipt, nil }
		if got, err := f.run(t, f.scope("task"), action); err != nil || got != receipt || applied != 1 || f.opened[0].closes != closes {
			t.Fatal(action, got, err, applied, f.opened[0].closes)
		}
		if _, err := f.run(t, f.scope("task"), action); err != nil || len(f.opened) != 1+closes {
			t.Fatal(action, "the next press met the same client", err, len(f.opened))
		}
	}
}

// A client was told that the turn ended, and the journal was not. Codex may list the
// turn as running all the same: no press sends a stop for it, over that client or a
// later one. The end of another turn holds no stop back.
func TestAStopIsNotAskedForATurnWhoseEndAClientWasTold(t *testing.T) {
	turn := task.Reference{ThreadID: "thread", TurnID: "turn"}
	for name, c := range map[string]struct {
		told    task.Reference
		renewed bool
		refused bool
	}{
		"the client is there":  {told: turn, refused: true},
		"the grant is renewed": {told: turn, renewed: true, refused: true},
		"another turn ended":   {told: task.Reference{ThreadID: "thread", TurnID: "before"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newHandoffFixture(t)
			scope := f.scope("task")
			if _, err := f.run(t, scope, task.Create); err != nil {
				t.Fatal(err)
			}
			applied := 0
			f.apply = func(context.Context, capability.HandoffEffect) (task.Receipt, error) {
				applied++
				return task.Receipt{State: task.Known}, nil
			}
			f.opened[0].ended = c.told
			if c.renewed {
				scope.Grant.Selection = fixtureSelection{binding: fixtureBinding(), socket: "renewed"}
			}
			for range 2 {
				_, err := f.stop(t, scope, turn)
				if c.refused && (err != task.ErrState || applied != 0) || !c.refused && (err != nil || applied == 0) {
					t.Fatal(err, applied)
				}
			}
		})
	}
}

// The end is told while a stop is refused, and that refusal costs the client.
func TestAClientGivenUpLeavesTheEndItWasTold(t *testing.T) {
	f := newHandoffFixture(t)
	scope, turn, applied := f.scope("task"), task.Reference{ThreadID: "thread", TurnID: "turn"}, 0
	receipt := task.Receipt{State: task.Rejected, Code: "CODEX_ACTIVE_TURN_REQUIRED"}
	f.apply = func(context.Context, capability.HandoffEffect) (task.Receipt, error) {
		applied++
		f.opened[0].ended, f.found = turn, &repo.Operation{Receipt: receipt, Settled: true}
		return receipt, nil
	}
	if got, err := f.stop(t, scope, turn); err != nil || got != receipt || f.opened[0].closes != 1 {
		t.Fatal(got, err, f.opened[0].closes)
	}
	f.found = nil
	if _, err := f.stop(t, scope, turn); err != task.ErrState || applied != 1 {
		t.Fatal("a stop of a turn known to have ended was asked", err, applied)
	}
}

// The time of an effect ran out before its intent was stored.
func TestAnEffectThatIsTooLateToBeStoredIsNotUnknown(t *testing.T) {
	for _, late := range []error{context.DeadlineExceeded, context.Canceled} {
		f := newHandoffFixture(t)
		f.apply = func(context.Context, capability.HandoffEffect) (task.Receipt, error) { return task.Receipt{}, late }
		if _, err := f.run(t, f.scope("task"), task.Create); err != task.ErrUnavailable {
			t.Fatal(err)
		}
	}
}

func TestDispatchOutlivesTheCallThatAsked(t *testing.T) {
	f := newHandoffFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	f.apply = func(ctx context.Context, _ capability.HandoffEffect) (task.Receipt, error) {
		cancel()
		return task.Receipt{State: task.Known}, ctx.Err()
	}
	defer f.claim(t, "operation")()
	if _, err := f.handoff.Dispatch(ctx, f.scope("task"), capability.HandoffEffect{Action: task.Create, OperationID: "operation", TaskID: "task"}); err != nil {
		t.Fatal("the end of the call reached the effect", err)
	}
}

func TestReadBindsOneRunAndReplacesALostClientOnce(t *testing.T) {
	f := newHandoffFixture(t)
	ctx := context.Background()
	scope := f.scope("task")
	read := func(answer error, times int) {
		t.Helper()
		calls := 0
		err := f.handoff.Read(ctx, scope, func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error {
			calls++
			return answer
		})
		if err != answer || calls != times {
			t.Fatal(err, calls)
		}
	}
	read(nil, 1)
	read(task.ErrConflict, 1)
	if len(f.opened) != 1 || f.effects[0] || f.dispatch(ctx, task.Intent{}) != task.ErrUnsupported {
		t.Fatal("read client replaced or able to dispatch")
	}
	scope.Turn.TurnID = "another"
	read(nil, 1)
	scope = f.scope("other")
	read(nil, 1)
	scope.Grant.Selection = fixtureSelection{binding: fixtureBinding(), socket: "renewed"}
	read(nil, 1)
	// Only a client that was there before may have lost its connection.
	read(task.ErrUnknown, 2)
	if len(f.opened) != 5 || len(f.retained(t).Clients) != 0 {
		t.Fatal("client crossed runs or grants", len(f.opened))
	}
	for _, client := range f.opened {
		if client.closes != 1 {
			t.Fatal("client not retired once")
		}
	}
	read(task.ErrUnknown, 1)
	if len(f.opened) != 6 {
		t.Fatal("lost client reused")
	}
}

type observedClient struct {
	clientport.ProfileClient
	closes atomic.Int32
	close  func() error
}

func (c *observedClient) Close(context.Context) error {
	c.closes.Add(1)
	return c.close()
}

func TestAReplayLeavesAFreshObservationUninterrupted(t *testing.T) {
	f := newHandoffFixture(t)
	ctx := context.Background()
	failure := errors.New("original cleanup failed")
	observing, resume := make(chan struct{}), make(chan struct{})
	first := &observedClient{close: func() error { return failure }}
	second := &observedClient{close: func() error { return nil }}
	f.open = func(clientport.ProfileClient) (clientport.ProfileClient, error) {
		if len(f.opened) == 1 {
			return first, nil
		}
		return second, nil
	}
	scope := f.scope("task")
	result := make(chan error, 1)
	go func() {
		result <- f.handoff.Read(ctx, scope, func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error {
			close(observing)
			<-resume
			if first.closes.Load() != 0 {
				return task.ErrUnknown
			}
			return nil
		})
	}()
	<-observing
	replay := scope
	replay.Turn.TurnID = "stored"
	err := f.handoff.Read(ctx, replay, func(_ context.Context, _ capability.HandoffTurn, route repo.SelectedJournal) error {
		stored := &repo.Operation{Intent: task.Intent{OperationID: "stored-operation", TaskID: scope.Turn.TaskID}, Settled: true}
		f.routes[1].op = stored
		got, err := route.Lookup(ctx, stored.Intent.OperationID)
		if got != stored {
			t.Fatal("replay did not find the stored operation")
		}
		return err
	})
	if err != nil || len(f.built) != 2 || f.built[0] != first || f.built[1] != second {
		t.Fatal("replay did not use its own turn", err)
	}
	close(resume)
	if err := <-result; err != nil {
		t.Fatal("fresh observation interrupted", err)
	}
	_, ended := f.service.Close(ctx, CloseCommand{})
	_, again := f.service.Close(ctx, CloseCommand{})
	if !errors.Is(ended, failure) || again != ended || first.closes.Load() != 1 || second.closes.Load() != 1 {
		t.Fatal(ended, again, first.closes.Load(), second.closes.Load())
	}
}

// Close ends a read that still runs: Farol does not wait for a provider to quit.
func TestCloseEndsAReadThatStillRuns(t *testing.T) {
	f := newHandoffFixture(t)
	ctx := context.Background()
	reading, closed := make(chan struct{}), make(chan struct{})
	client := &observedClient{close: func() error { close(closed); return nil }}
	f.open = func(clientport.ProfileClient) (clientport.ProfileClient, error) { return client, nil }
	result := make(chan error, 1)
	go func() {
		result <- f.handoff.Read(ctx, f.scope("task"), func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error {
			close(reading)
			<-closed
			return task.ErrUnknown
		})
	}()
	<-reading
	if _, err := f.service.Close(ctx, CloseCommand{}); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != task.ErrUnknown || client.closes.Load() != 1 {
		t.Fatal(err, client.closes.Load())
	}
}

func TestOnlyTheLastBorrowerRetiresADetachedObserver(t *testing.T) {
	f := newHandoffFixture(t)
	ctx := context.Background()
	scope := f.scope("task")
	err := f.handoff.Read(ctx, scope, func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error {
		calls := 0
		err := f.handoff.Read(ctx, scope, func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error {
			calls++
			if calls == 1 {
				return task.ErrUnknown
			}
			return nil
		})
		if err != nil || calls != 2 || len(f.opened) != 2 || f.opened[0].closes != 0 {
			t.Fatal("replacement interrupted a borrower", err, calls, f.events)
		}
		return task.ErrUnknown
	})
	if err != task.ErrUnknown || f.opened[0].closes != 1 || f.opened[1].closes != 0 || f.service.observer == nil || f.service.observer.client != f.opened[1] {
		t.Fatal("late failure retired the wrong observer", err, f.events)
	}
	if err := f.service.release(ctx, f.opened[0]); err != nil || f.opened[0].closes != 1 {
		t.Fatal("retirement recreated a registration", err, f.events)
	}
}

func TestReleaseJoinsTheOriginalRetirement(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	started, resume := make(chan struct{}), make(chan struct{})
	failure := errors.New("cleanup failed")
	client := &observedClient{close: func() error {
		close(started)
		<-resume
		return failure
	}}
	f.service.clients[client] = registration{purpose: handoffRead}
	done := make(chan error, 2)
	go func() { done <- f.service.release(ctx, client) }()
	<-started
	go func() { done <- f.service.release(ctx, client) }()
	close(resume)
	if <-done != failure || <-done != failure {
		t.Fatal("a release lost the cleanup failure")
	}
	if _, err := f.service.Close(ctx, CloseCommand{}); !errors.Is(err, failure) || client.closes.Load() != 1 {
		t.Fatal("Close lost the original retirement", err, client.closes.Load())
	}
}

func TestHandoffBuildFailureNeverRegistersClient(t *testing.T) {
	for _, effects := range []bool{false, true} {
		f := newHandoffFixture(t)
		f.handoff.build = func(repo.SelectedJournal, clientport.ProfileClient, peer.Authority, bool) (capability.HandoffTurn, error) {
			if len(f.service.clients) != 0 {
				t.Fatal("provisional client visible")
			}
			return nil, task.ErrInvalid
		}
		var err error
		if effects {
			_, err = f.run(t, f.scope("task"), task.Create)
		} else {
			err = f.handoff.Read(context.Background(), f.scope("task"), nil)
		}
		if err != task.ErrInvalid || len(f.opened) != 1 || f.opened[0].closes != 1 || len(f.retained(t).Clients) != 0 {
			t.Fatal(err, f.events)
		}
	}
}

func TestHandoffBuilderPanicClosesTheProvisionalClientAndUnlocks(t *testing.T) {
	for _, path := range []string{"effect", "read"} {
		t.Run(path, func(t *testing.T) {
			f := newHandoffFixture(t)
			fault := errors.New("builder panic")
			f.handoff.build = func(repo.SelectedJournal, clientport.ProfileClient, peer.Authority, bool) (capability.HandoffTurn, error) {
				f.held()
				panic(fault)
			}
			ctx := context.Background()
			done := make(chan any, 1)
			go func() {
				defer func() { done <- recover() }()
				if path == "effect" {
					_, _ = f.run(t, f.scope("task"), task.Create)
				} else {
					_ = f.handoff.Read(ctx, f.scope("task"), nil)
				}
			}()
			select {
			case got := <-done:
				if got != fault {
					t.Fatal("builder panic lost", got)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("claim release blocked after panic")
			}
			if !f.gate.TryLock() {
				t.Fatal("builder left the lifetime locked")
			}
			f.gate.Unlock()
			if len(f.opened) != 1 || f.opened[0].closes != 1 || f.opened[0].abandoned || len(f.service.clients) != 0 {
				t.Fatal("provisional client leaked", f.events)
			}
			if _, err := f.service.Close(ctx, CloseCommand{}); err != nil || f.opened[0].closes != 1 {
				t.Fatal("lifetime cleanup failed", err, f.events)
			}
		})
	}
}

func TestHandoffGrantIsSealedBeforeOpeningTheClient(t *testing.T) {
	f := newHandoffFixture(t)
	scope := f.scope("task")
	f.open = func(c clientport.ProfileClient) (clientport.ProfileClient, error) {
		scope.Grant.Authority = &fixtureAuthority{f: f.fixture, recheck: task.ErrIdentity}
		return c, nil
	}
	if _, err := f.run(t, scope, task.Create); err != nil {
		t.Fatal(err)
	}
	if err := f.grant(context.Background(), fixtureBinding()); err != nil {
		t.Fatal("the caller changed an existing grant", err)
	}
	if _, err := f.run(t, scope, task.Message); err != nil {
		t.Fatal(err)
	}
	if err := f.grant(context.Background(), fixtureBinding()); err != task.ErrIdentity {
		t.Fatal("the next operation kept an old grant", err)
	}
}

func TestHandoffOldClientCannotDispatchForNewRun(t *testing.T) {
	f := newHandoffFixture(t)
	if _, err := f.run(t, f.scope("prior"), task.Create); err != nil {
		t.Fatal(err)
	}
	old := f.dispatch
	if err := f.boundary(t, task.Message, func(_ *fixtureRoute, _ *task.Intent) { f.dispatch = old }); err != task.ErrIdentity {
		t.Fatal("previous task's client crossed the write boundary", err)
	}
}

func TestStandingFollowsTheAdmissionOfThisRun(t *testing.T) {
	f := newHandoffFixture(t)
	scope := f.scope("task")
	if f.handoff.Standing(context.Background(), scope.Turn) {
		t.Fatal("an unselected turn stands")
	}
	if _, err := f.run(t, scope, task.Create); err != nil {
		t.Fatal(err)
	}
	if f.handoff.Standing(context.Background(), scope.Turn) {
		t.Fatal("standing without an admission")
	}
	f.routes[0].current = &scope.Turn
	if !f.handoff.Standing(context.Background(), scope.Turn) {
		t.Fatal("a held admission does not stand")
	}
}

func TestCloseRetiresTheClientsOfAHandoff(t *testing.T) {
	f := newHandoffFixture(t)
	if _, err := f.run(t, f.scope("task"), task.Create); err != nil {
		t.Fatal(err)
	}
	if err := f.handoff.Read(context.Background(), f.scope("task"), func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Close(context.Background(), CloseCommand{}); err != nil {
		t.Fatal(err)
	}
	if len(f.opened) != 2 || f.opened[0].closes != 1 || f.opened[1].closes != 1 || f.routes[0].fenced.Load() != 1 {
		t.Fatal("close missed a client or a route")
	}
	if _, err := f.handoff.Hold(context.Background()); err != task.ErrUnavailable {
		t.Fatal("a closed lifetime lets a change in", err)
	}
	if handoff, err := NewHandoff(nil, nil); handoff != nil || err == nil {
		t.Fatal("handoff without a lifetime")
	}
}

func TestSourceJoinsItsSelectionToTheCurrentParent(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	original := &Source{selection: f.authority, profile: f.service, original: f.turn().Parent}
	if err := original.RecheckParent(ctx, original.original); err != task.ErrUnavailable {
		t.Fatal("unselected parent was current", err)
	}
	first, err := original.selectParent(ctx, "chat")
	if err != nil {
		t.Fatal(err)
	}
	next, err := first.selectParent(ctx, "chat")
	if err != nil {
		t.Fatal(err)
	}
	grant, parent := first.Joined()
	nextGrant, nextParent := next.Joined()
	if first == next || grant != nextGrant || parent == nextParent || original.parent != nil {
		t.Fatal("follow-up replaced the grant or reused the parent")
	}
	f.calls = nil
	f.authority.resolvedValue = fixtureBinding()
	if b, err := next.Resolve(ctx, task.Selection{}); err != nil || b != fixtureBinding() || next.Recheck(ctx, b) != nil || next.RecheckParent(ctx, original.original) != nil {
		t.Fatal(b, err)
	}
	if len(f.calls) != 3 || f.calls[2] != "parent" {
		t.Fatal(f.calls)
	}
	f.onParent = func() { f.closed.Store(true) }
	if err := next.RecheckParent(ctx, original.original); err != task.ErrUnavailable {
		t.Fatal("late close ignored", err)
	}
}

func TestSourceRefusesUnavailableForeignAndBrokenParents(t *testing.T) {
	broken := errors.New("broken")
	ctx := context.Background()
	var absent *Source
	for name, source := range map[string]*Source{"nil": absent, "selection": {}, "profile": {selection: &fixtureAuthority{}}} {
		if next, err := source.selectParent(ctx, "chat"); next != nil || err != task.ErrUnavailable {
			t.Fatal(name, next, err)
		}
	}
	for name, c := range map[string]struct {
		change func(*fixture, *peer.ProfileChat)
		handle string
		want   error
	}{
		"closed":  {func(f *fixture, _ *peer.ProfileChat) { f.closed.Store(true) }, "chat", task.ErrUnavailable},
		"missing": {func(*fixture, *peer.ProfileChat) {}, "missing", task.ErrIdentity},
		"foreign": {func(_ *fixture, c *peer.ProfileChat) { c.Binding.TaskID = "other" }, "chat", task.ErrIdentity},
		"admission": {func(_ *fixture, c *peer.ProfileChat) {
			c.Admission = func() (func(task.Parent) (peer.ProfileParent, error), error) { return nil, broken }
		}, "chat", task.ErrUnavailable},
		"peer": {func(_ *fixture, c *peer.ProfileChat) {
			c.Admission = func() (func(task.Parent) (peer.ProfileParent, error), error) {
				return func(task.Parent) (peer.ProfileParent, error) { return nil, broken }, nil
			}
		}, "chat", broken},
		"current": {func(f *fixture, _ *peer.ProfileChat) { f.parentErr = broken }, "chat", broken},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			first, err := (&Source{selection: f.authority, profile: f.service, original: f.turn().Parent}).selectParent(ctx, "chat")
			if err != nil {
				t.Fatal(err)
			}
			chat := f.chats["chat"]
			c.change(f, &chat)
			f.chats["chat"] = chat
			if next, err := first.selectParent(ctx, c.handle); next != nil || err != c.want {
				t.Fatal(next, err)
			}
		})
	}
}

func TestSameChatTaskAcceptsOnlyTheExactTurnOrALaterOne(t *testing.T) {
	old := fixtureChat(&fixture{}).Binding
	old.TurnGeneration = 2
	later := old
	later.TurnGeneration, later.TurnID, later.OperationID = 3, "next", "next-operation"
	if !sameChatTask(old, old) || !sameChatTask(old, later) {
		t.Fatal("original Chat task refused")
	}
	for name, change := range map[string]func(*peer.ProfileChatBinding){
		"profile":     func(b *peer.ProfileChatBinding) { b.ProfileID = "other" },
		"generation":  func(b *peer.ProfileChatBinding) { b.BackendGeneration = "other" },
		"owner":       func(b *peer.ProfileChatBinding) { b.OwnerID = "other" },
		"session":     func(b *peer.ProfileChatBinding) { b.SessionID = "other" },
		"task":        func(b *peer.ProfileChatBinding) { b.TaskID = "other" },
		"epoch":       func(b *peer.ProfileChatBinding) { b.TaskEpoch++ },
		"participant": func(b *peer.ProfileChatBinding) { b.ParticipantID = "other" },
		"older":       func(b *peer.ProfileChatBinding) { b.TurnGeneration = 1 },
	} {
		next := later
		change(&next)
		if sameChatTask(old, next) {
			t.Fatal(name, "another Chat task accepted")
		}
	}
	changed := old
	changed.TurnID = "other"
	if sameChatTask(old, changed) {
		t.Fatal("same generation with another turn accepted")
	}
}

// returned is a join of calls that all came back.
func returned(context.Context) bool { return true }

// joinedAll retires with every call back.
func joinedAll[L Lifetime](shared *Shared[L]) func(context.Context) error {
	return func(ctx context.Context) error { return shared.Retire(ctx, returned) }
}

// opening is how a composition says whether its opening was plainly refused.
type opening struct {
	code    string
	refused bool
}

func (o *opening) Error() string { return o.code }
func (o *opening) Refused() bool { return o.refused }

type ending struct {
	closes int
	err    error
}

func (e *ending) Close(context.Context) error { e.closes++; return e.err }

type working struct {
	opens  int
	err    error
	closed []store.SelectedJoins
}

func (w *working) Open(ctx context.Context) (store.SelectedScratch, error) {
	w.opens++
	if ctx.Err() != nil {
		return store.SelectedScratch{}, ctx.Err()
	}
	return store.SelectedScratch{Path: "/private/scratch", Device: 1, Inode: 2}, w.err
}
func (w *working) Close(_ context.Context, joins store.SelectedJoins) error {
	w.closed = append(w.closed, joins)
	return nil
}

func TestOneLifetimeAndOneScratchServeBothUsers(t *testing.T) {
	directory, lifetime := &working{}, &ending{}
	opens := 0
	shared := NewShared(directory, func() (*ending, error) { opens++; return lifetime, nil }, context.WithTimeout)
	var both sync.WaitGroup
	for range 8 {
		both.Add(1)
		go func() {
			defer both.Done()
			if got, err := shared.Open(); got != lifetime || err != nil {
				t.Error(got, err)
			}
		}()
	}
	both.Wait()
	// The call that happened to open the scratch may end; the directory stays.
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	first, err := shared.Scratch().Open(ended)
	second, again := shared.Scratch().Open(context.Background())
	if opens != 1 || directory.opens != 1 || err != nil || again != nil || first != second || first.Path == "" {
		t.Fatal(opens, directory.opens, err, again)
	}
	if err := shared.Retire(context.Background(), returned); err != nil || lifetime.closes != 1 {
		t.Fatal(err, lifetime.closes)
	}
	if got, err := shared.Open(); got != nil || err != task.ErrUnavailable {
		t.Fatal("reopened", got, err)
	}
	if _, err := shared.Scratch().Open(context.Background()); err != task.ErrUnavailable {
		t.Fatal("the scratch opened after the run", err)
	}
	if err := shared.Scratch().Close(context.Background(), store.SelectedJoins{OriginalClientExit: true, ReadHandlersDrained: true}); err != nil ||
		directory.closed[0] != (store.SelectedJoins{OriginalClientExit: true, ReadHandlersDrained: true}) {
		t.Fatal(err, directory.closed)
	}
}

func TestAClientThatMayRunOnIsNotCalledJoined(t *testing.T) {
	directory, lifetime := &working{}, &ending{err: task.ErrUnknown}
	shared := NewShared(directory, func() (*ending, error) { return lifetime, task.ErrState }, context.WithTimeout)
	// A lifetime answered beside an error is still ended.
	if got, err := shared.Open(); got != lifetime || err != task.ErrState {
		t.Fatal(got, err)
	}
	if err := shared.Retire(context.Background(), returned); !errors.Is(err, task.ErrUnknown) || lifetime.closes != 1 {
		t.Fatal(err, lifetime.closes)
	}
	_ = shared.Scratch().Close(context.Background(), store.SelectedJoins{OriginalClientExit: true, ReadHandlersDrained: true})
	if directory.closed[0] != (store.SelectedJoins{ReadHandlersDrained: true}) {
		t.Fatal(directory.closed)
	}
}

// stalled is a lifetime whose opening and whose end wait for the test.
type stalled struct {
	entered, release chan struct{}
	closes           atomic.Int32
}

func (s *stalled) Close(context.Context) error {
	s.closes.Add(1)
	if s.entered != nil {
		close(s.entered)
		<-s.release
	}
	return nil
}

// retiredWithin runs Retire under a short budget and refuses one that outlasts it.
func retiredWithin(t *testing.T, retire func(context.Context) error) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	t.Cleanup(cancel)
	done := make(chan error, 1)
	go func() { done <- retire(ctx) }()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("Retire waited past its budget")
		return nil
	}
}

func TestRetireDoesNotWaitForAStalledOpeningAndTheOpenerEndsWhatArrives(t *testing.T) {
	directory, lifetime := &working{}, &stalled{}
	entered, release := make(chan struct{}), make(chan struct{})
	shared := NewShared(directory, func() (*stalled, error) { close(entered); <-release; return lifetime, nil }, context.WithTimeout)
	opened := make(chan error, 2)
	go func() { _, err := shared.Open(); opened <- err }()
	<-entered
	go func() { _, err := shared.Open(); opened <- err }()
	if err := retiredWithin(t, joinedAll(shared)); err != task.ErrUnknown {
		t.Fatal("a stalled opening was not told as unknown", err)
	}
	_ = shared.Scratch().Close(context.Background(), store.SelectedJoins{OriginalClientExit: true, ReadHandlersDrained: true})
	if directory.closed[0].OriginalClientExit {
		t.Fatal("the scratch of an opening still under way was called joined", directory.closed)
	}
	close(release)
	for range 2 {
		if err := <-opened; err != task.ErrUnavailable {
			t.Fatal("a lifetime that arrived after the end was handed out", err)
		}
	}
	if lifetime.closes.Load() != 1 {
		t.Fatal("the late lifetime was not ended", lifetime.closes.Load())
	}
}

func TestRetireDoesNotWaitForAStalledEndOrScratch(t *testing.T) {
	lifetime := &stalled{entered: make(chan struct{}), release: make(chan struct{})}
	defer close(lifetime.release)
	directory := &working{}
	shared := NewShared(directory, func() (*stalled, error) { return lifetime, nil }, context.WithTimeout)
	if _, err := shared.Open(); err != nil {
		t.Fatal(err)
	}
	if err := retiredWithin(t, joinedAll(shared)); err != task.ErrUnknown {
		t.Fatal("a stalled end was not told as unknown", err)
	}
	held := &holding{entered: make(chan struct{}), release: make(chan struct{})}
	defer close(held.release)
	stuck := NewShared(held, func() (*stalled, error) { return nil, nil }, context.WithTimeout)
	go func() { _, _ = stuck.Scratch().Open(context.Background()) }()
	<-held.entered
	if err := retiredWithin(t, joinedAll(stuck)); err != nil {
		t.Fatal("the end waited for the scratch", err)
	}
}

// holding is a directory whose opening waits for the test.
type holding struct {
	working
	entered, release chan struct{}
}

func (h *holding) Open(context.Context) (store.SelectedScratch, error) {
	close(h.entered)
	<-h.release
	return store.SelectedScratch{}, nil
}

// What an opening left in doubt reaches the end of the run; a plain refusal of
// the opening does not.
func TestRetireTellsAnOpeningItCannotCallRefused(t *testing.T) {
	for name, c := range map[string]struct {
		err     error
		unknown bool
	}{
		"refused":     {&opening{"TASK_RUNTIME_UNAVAILABLE", true}, false},
		"unavailable": {task.ErrUnavailable, false},
		"unknown":     {&opening{"TASK_RUNTIME_OUTCOME_UNKNOWN", false}, true},
		"refused over a journal that did not close": {errors.Join(&opening{"TASK_RUNTIME_OWNER_UNAVAILABLE", true}, task.ErrUnknown), true},
		"anything else": {task.ErrState, true},
	} {
		directory := &working{}
		shared := NewShared(directory, func() (*ending, error) { return nil, c.err }, context.WithTimeout)
		if _, err := shared.Open(); err != c.err {
			t.Fatal(name, err)
		}
		err := shared.Retire(context.Background(), returned)
		if errors.Is(err, task.ErrUnknown) != c.unknown || !c.unknown && err != nil {
			t.Fatal(name, "told", err)
		}
		_ = shared.Scratch().Close(context.Background(), store.SelectedJoins{OriginalClientExit: true, ReadHandlersDrained: true})
		if directory.closed[0].OriginalClientExit == c.unknown {
			t.Fatal(name, "the scratch was told", directory.closed)
		}
	}
}

func TestRetireOpensNothingAndFailuresAreKept(t *testing.T) {
	directory := &working{err: task.ErrState}
	opens := 0
	refused := &opening{"TASK_RUNTIME_UNAVAILABLE", true}
	shared := NewShared(directory, func() (*ending, error) { opens++; return nil, refused }, context.WithTimeout)
	for range 2 {
		if got, err := shared.Open(); got != nil || err != error(refused) {
			t.Fatal(got, err)
		}
		if _, err := shared.Scratch().Open(context.Background()); err != task.ErrState {
			t.Fatal(err)
		}
	}
	if opens != 1 || directory.opens != 1 {
		t.Fatal("a failed opening was tried again", opens, directory.opens)
	}
	untouched := NewShared(&working{}, func() (*ending, error) { t.Fatal("opened to retire"); return nil, nil }, context.WithTimeout)
	for _, s := range []*Shared[*ending]{shared, untouched} {
		if err := s.Retire(context.Background(), returned); err != nil {
			t.Fatal(err)
		}
	}
}
