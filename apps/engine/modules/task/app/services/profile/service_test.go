package profile

// Port doubles only: no journal storage, provider, Chat owner or wire surface is
// exercised here. The whole-graph behaviour is covered from composition.
import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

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

func (f *fixture) command(turn capability.ProfileTurn) SelectCommand {
	return SelectCommand{Turn: turn, Build: func(route repo.SelectedJournal, _ clientport.ProfileClient, _ peer.Authority) (any, error) {
		return route, nil
	}}
}

func (f *fixture) selected(t *testing.T, turn capability.ProfileTurn) *fixtureRoute {
	t.Helper()
	if _, err := f.service.Select(context.Background(), f.command(turn)); err != nil {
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

func TestAvailableRefusesAbsentCancelledAndClosedLifetimes(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if out, err := f.service.Available(ctx, AvailableQuery{}); out == nil || err != nil {
		t.Fatal(out, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	var absent *Service
	for name, refused := range map[string]func() (*AvailableResult, error){
		"cancelled": func() (*AvailableResult, error) { return f.service.Available(cancelled, AvailableQuery{}) },
		"context":   func() (*AvailableResult, error) { return f.service.Available(nil, AvailableQuery{}) },
		"absent":    func() (*AvailableResult, error) { return absent.Available(ctx, AvailableQuery{}) },
		"closed": func() (*AvailableResult, error) {
			f.closed.Store(true)
			return f.service.Available(ctx, AvailableQuery{})
		},
	} {
		if out, err := refused(); out != nil || err != task.ErrUnavailable {
			t.Fatal(name, out, err)
		}
	}
}
