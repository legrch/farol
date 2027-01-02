package profile

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type fixtureSelection struct {
	binding task.Binding
	socket  string
}

func (s fixtureSelection) Binding() task.Binding { return s.binding }

type fixtureRoute struct {
	capabilityport.SelectedJournal
	f       *fixture
	scope   task.CurrentBinding
	op      *repoport.OperationRecord
	state   *repoport.Snapshot
	current *task.CurrentBinding
	errs    map[string]error
	fenced  atomic.Int32
}

func (r *fixtureRoute) FindOperation(context.Context, string) (*repoport.OperationRecord, error) {
	r.f.log("lookup")
	return r.op, r.errs["lookup"]
}

func (r *fixtureRoute) FindTask(context.Context, string) (*repoport.Snapshot, error) {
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

func (r *fixtureRoute) Sendable(action task.Action) error {
	r.f.log("sendable")
	r.f.asked = action
	return r.errs["sendable"]
}

type fixtureOwner struct {
	f  *fixture
	id string
}

func (o *fixtureOwner) Select(b task.CurrentBinding) (capabilityport.SelectedJournal, error) {
	if o.f.routeErr != nil {
		return nil, o.f.routeErr
	}
	route := &fixtureRoute{
		f:     o.f,
		scope: b,
		errs:  map[string]error{},
	}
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
	t       *testing.T
	gate    sync.Mutex
	closed  atomic.Bool
	profile *Capability
	// build composes each turn of the lifetime.
	build    buildFunc
	bound    bool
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
	unreadable bool
	found      *repoport.OperationRecord
	lookupErr  error
	asked      task.Action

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

func (f *fixture) Owner(id string) (capabilityport.ProfileOwner, error) {
	if f.ownerErr != nil {
		return nil, f.ownerErr
	}
	f.owners++
	return &fixtureOwner{
		f:  f,
		id: id,
	}, nil
}

func (f *fixture) Unreadable() bool { return f.unreadable }

func (*fixture) Fenced() bool { return false }

func (f *fixture) RejectUnstarted(context.Context, repoport.Snapshot) error {
	return domain.ErrUnavailable
}

func (f *fixture) Release(context.Context, repoport.ReleaseTaskParams) (uint64, error) {
	return 0, domain.ErrUnavailable
}

func (f *fixture) List(context.Context) ([]repoport.ProfileTask, error) {
	return nil, domain.ErrUnavailable
}

func (f *fixture) FindOperation(context.Context, string) (*repoport.OperationRecord, error) {
	f.log("journal")
	return f.found, f.lookupErr
}

func (f *fixture) FindTask(context.Context, string) (*repoport.Snapshot, error) {
	return nil, domain.ErrUnavailable
}

func (f *fixture) Close() error {
	f.events = append(f.events, "journal")
	if f.onJournal != nil {
		f.onJournal()
	}
	return f.journalErr
}

func (f *fixture) Open(input clientport.OpenParams) (clientport.ProfileClient, error) {
	grant, dispatch := input.Grant, input.Dispatch

	f.held()
	f.grant, f.dispatch = grant, dispatch
	c := &fixtureClient{f: f}
	f.opened = append(f.opened, c)
	if f.open != nil {
		return f.open(c)
	}
	return c, nil
}

type fixtureAuthority struct {
	f             *fixture
	resolve       error
	recheck       error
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

func (a *fixtureAuthority) run() {
	if a.after != nil {
		a.after()
	}
}

func fixtureBinding() task.Binding {
	root := task.Root{
		Path:               "/fixture/project",
		Device:             "1",
		Inode:              "2",
		GitCommonDirectory: "/fixture/project/.git",
	}
	return task.Binding{
		Provider:     task.Codex,
		ProfileID:    "profile",
		HostID:       "host",
		ProjectID:    "project",
		WorkspaceID:  "workspace",
		Project:      root,
		Writer:       root,
		ModelAlias:   "alias",
		Model:        "model",
		Effort:       "high",
		ConfigDigest: strings.Repeat("a", 64),
	}
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{
		t:     t,
		bound: true,
	}
	f.authority = &fixtureAuthority{f: f}
	made, err := New(f.dependencies())
	if err != nil {
		t.Fatal(err)
	}
	f.profile = made
	return f
}

func (f *fixture) Bound() bool {
	return f.bound
}

func (*fixture) NewFlag() clientport.ProfileFlag {
	return &atomic.Bool{}
}

func (f *fixture) dependencies() Deps {
	return Deps{
		OwnerID:           "owner",
		ProfileID:         "profile",
		BackendGeneration: "generation",
		Parent:            f,
		Journal:           f,
		Clients:           f,
		Gate:              &f.gate,
		Closed:            &f.closed,
		Turns: buildFunc(func(route capabilityport.SelectedJournal, over clientport.ProfileClient, authority peerport.Authority, effects bool) (capabilityport.HandoffTurn, error) {
			return f.build(route, over, authority, effects)
		}),
		Flags: f,
	}
}

// held is what the lifetime holds, read under its gate.
type held struct {
	Tasks   int
	Routes  int
	Clients []string
}

func (f *fixture) retained(t *testing.T) held {
	t.Helper()
	f.gate.Lock()
	defer f.gate.Unlock()
	out := held{
		Tasks:  len(f.profile.tasks),
		Routes: len(f.profile.routes),
	}
	for _, entry := range f.profile.clients {
		out.Clients = append(out.Clients, entry.purpose)
	}
	return out
}

// buildFunc stands for the turns of composition.
type buildFunc func(capabilityport.SelectedJournal, clientport.ProfileClient, peerport.Authority, bool) (capabilityport.HandoffTurn, error)

func (b buildFunc) Build(input capabilityport.BuildParams) (capabilityport.HandoffTurn, error) {
	route, over, authority, effects := input.Route, input.Over, input.Authority, input.Effects

	return b(route, over, authority, effects)
}

// handoffFixture is a lifetime whose turns do what the test scripts.
type handoffFixture struct {
	*fixture
	apply   func(context.Context, capabilityport.HandoffEffect) (task.Receipt, error)
	built   []clientport.ProfileClient
	effects []bool
	caller  error
}

type handoffTurn struct {
	capabilityport.HandoffTurn
	f *handoffFixture
}

func (t handoffTurn) Apply(ctx context.Context, effect capabilityport.HandoffEffect) (task.Receipt, error) {
	return t.f.apply(ctx, effect)
}

func newHandoffFixture(t *testing.T) *handoffFixture {
	t.Helper()
	return newHandoffOver(t, newFixture(t))
}

// newHandoffOver serves the handoff over the lifetime of an existing fixture.
func newHandoffOver(t *testing.T, over *fixture) *handoffFixture {
	t.Helper()
	f := &handoffFixture{fixture: over}
	f.apply = func(context.Context, capabilityport.HandoffEffect) (task.Receipt, error) {
		return task.Receipt{State: task.Known}, nil
	}
	f.build = func(_ capabilityport.SelectedJournal, over clientport.ProfileClient, _ peerport.Authority, effects bool) (capabilityport.HandoffTurn, error) {
		f.built, f.effects = append(f.built, over), append(f.effects, effects)
		return handoffTurn{f: f}, nil
	}
	return f
}

func (f *handoffFixture) scope(id string) capabilityport.HandoffScope {
	return capabilityport.HandoffScope{
		Turn: task.CurrentBinding{
			OwnerID:       "owner",
			SessionID:     "session",
			TaskID:        id,
			TaskEpoch:     1,
			ParticipantID: "participant",
			TurnID:        "turn",
		},
		Grant: &capabilityport.HandoffGrant{
			Origin: codex.ProfileOrigin{
				ProfileID:         "profile",
				BackendGeneration: "generation",
				OwnerID:           "owner",
			},
			Selection: fixtureSelection{binding: fixtureBinding()},
			Authority: f.authority,
			See:       true,
			Control:   true,
		},
	}
}

func (f *handoffFixture) claim(t *testing.T, operation string) func() {
	t.Helper()
	release, err := f.profile.Claim(capabilityport.ClaimParams{
		OperationID: operation,
		Caller:      func(context.Context) error { f.log("caller"); return f.caller },
	})
	if err != nil {
		t.Fatal(err)
	}
	return release
}

// run dispatches one claimed effect.
func (f *handoffFixture) run(t *testing.T, scope capabilityport.HandoffScope, action task.Action) (task.Receipt, error) {
	t.Helper()
	defer f.claim(t, "operation")()
	return f.profile.Dispatch(context.Background(), capabilityport.DispatchParams{
		Scope: scope,
		Effect: capabilityport.HandoffEffect{
			Action:      action,
			OperationID: "operation",
			TaskID:      scope.Turn.TaskID,
		},
	})
}

// stop dispatches one claimed stop of exactly this turn.
func (f *handoffFixture) stop(t *testing.T, scope capabilityport.HandoffScope, turn task.Reference) (task.Receipt, error) {
	t.Helper()
	defer f.claim(t, "operation")()
	return f.profile.Dispatch(context.Background(), capabilityport.DispatchParams{
		Scope: scope,
		Effect: capabilityport.HandoffEffect{
			Action:      task.Cancel,
			OperationID: "operation",
			TaskID:      scope.Turn.TaskID,
			Expected:    turn,
		},
	})
}

// boundary calls the client's hook from inside a dispatch, where the client
// stands before its first byte.
func (f *handoffFixture) boundary(t *testing.T, action task.Action, change func(*fixtureRoute, *task.Intent)) error {
	t.Helper()
	scope := f.scope("task")
	b := scope.Turn
	intent := task.Intent{
		OperationID: "operation",
		TaskID:      b.TaskID,
		Action:      action,
		Binding:     fixtureBinding(),
		Admission: task.AdmissionBinding{
			OwnerID:       b.OwnerID,
			SessionID:     b.SessionID,
			TaskID:        b.TaskID,
			TaskEpoch:     b.TaskEpoch,
			ParticipantID: b.ParticipantID,
			TurnID:        b.TurnID,
		},
	}
	if action != task.Create {
		intent.Expected = task.Reference{
			ThreadID: "thread",
			TurnID:   "provider-turn",
		}
	}
	state := task.AdmissionActive
	if action == task.Cancel {
		intent.ExactDispatchID, state = "dispatch", task.AdmissionRevoked
	}
	var refused error
	f.apply = func(ctx context.Context, _ capabilityport.HandoffEffect) (task.Receipt, error) {
		route := f.routes[len(f.routes)-1]
		op, current := repoport.OperationRecord{Intent: intent}, b
		route.op, route.current = &op, &current
		reference := intent.Expected
		if reference == (task.Reference{}) {
			reference = task.Reference{
				ThreadID: "thread",
				TurnID:   "provider-turn",
			}
		}
		route.state = &repoport.Snapshot{
			Pending: intent.OperationID,
			Task: restored(t, task.Stored{
				ID:      intent.TaskID,
				Binding: intent.Binding,
				Admission: task.ExecutionAdmission{
					Binding: intent.Admission,
					State:   state,
				},
				Run: task.Run{
					DispatchID: "dispatch",
					Reference:  reference,
					Lifecycle:  task.Running,
				},
			}),
		}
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

// The turns and the flags are all a lifetime cannot be made without.
func TestNewRefusesALifetimeWithoutTurnsOrFlags(t *testing.T) {
	f := newFixture(t)
	turns, flags := f.dependencies(), f.dependencies()
	turns.Turns, flags.Flags = nil, nil
	for name, d := range map[string]Deps{
		"nothing": {},
		"turns":   turns,
		"flags":   flags,
	} {
		if made, err := New(d); made != nil || err != domain.ErrUnavailable {
			t.Fatal(name, made, err)
		}
	}
}

func restored(t *testing.T, s task.Stored) task.Task {
	t.Helper()
	v, err := task.Rehydrate(s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// revised is the task with some of its parts stored differently.
func revised(t *testing.T, v task.Task, change func(*task.Stored)) task.Task {
	t.Helper()
	s := task.Stored{
		Admission: v.Admission(),
		ID:        v.ID(),
		Binding:   v.Binding(),
		Parent:    v.Parent(),
		Run:       v.Run(),
	}
	change(&s)
	return restored(t, s)
}

func TestSealRefusesAGrantWithoutItsPorts(t *testing.T) {
	f := newHandoffFixture(t)
	selection, authority := f.scope("task"), f.scope("task")
	selection.Grant.Selection = nil
	authority.Grant.Authority = nil
	for _, scope := range []capabilityport.HandoffScope{selection, authority} {
		if err := f.profile.seal(context.Background(), &scope); err != domain.ErrInvalid {
			t.Fatal("admitted a grant without a port", err)
		}
	}
}
