package profile

import (
	"context"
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
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Port doubles only: no journal storage, provider, Chat owner or wire surface is
// exercised here. The whole-graph behaviour is covered from composition.

type fixtureSelection struct {
	binding task.Binding
	socket  string
}

func (s fixtureSelection) Binding() task.Binding { return s.binding }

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
	found      *repo.Operation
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

func (f *fixture) Owner(id string) (repo.ProfileOwner, error) {
	if f.ownerErr != nil {
		return nil, f.ownerErr
	}
	f.owners++
	return &fixtureOwner{f: f, id: id}, nil
}

func (f *fixture) Unreadable() bool { return f.unreadable }
func (*fixture) Fenced() bool       { return false }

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
	root := task.Root{Path: "/fixture/project", Device: "1", Inode: "2", GitCommonDirectory: "/fixture/project/.git"}
	return task.Binding{Provider: task.Codex, ProfileID: "profile", HostID: "host", ProjectID: "project", WorkspaceID: "workspace", Project: root, Writer: root, ModelAlias: "alias", Model: "model", Effort: "high", ConfigDigest: strings.Repeat("a", 64)}
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, bound: true}
	f.authority = &fixtureAuthority{f: f}
	f.service = New(Dependencies{OwnerID: "owner", ProfileID: "profile", BackendGeneration: "generation",
		Bound:   func() bool { return f.bound },
		Journal: f, Clients: f, Gate: &f.gate, Closed: &f.closed,
		NewFlag: func() clientport.ProfileFlag { return &atomic.Bool{} },
		Missing: func(v any) bool {
			value := reflect.ValueOf(v)
			return v == nil || value.Kind() == reflect.Pointer && value.IsNil()
		},
	})
	return f
}

func (f *fixture) retained(t *testing.T) *RetainedResult {
	t.Helper()
	out, err := f.service.Retained(context.Background(), RetainedQuery{Clients: true})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

var registryPeer = wire.Context{ProfileId: "profile", BackendGeneration: "backend"}

// buildFunc stands for the turns of composition.
type buildFunc func(repo.SelectedJournal, clientport.ProfileClient, peer.Authority, bool) (capability.HandoffTurn, error)

func (b buildFunc) Build(route repo.SelectedJournal, over clientport.ProfileClient, authority peer.Authority, effects bool) (capability.HandoffTurn, error) {
	return b(route, over, authority, effects)
}
