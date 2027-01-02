//go:build darwin || linux

package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	fencecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/fence"
	lifecyclecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/lifecycle"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	lifecyclesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	fencerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/fence"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

var (
	ctx = context.Background()
	a   = strings.Repeat("a", 64)
	b   = strings.Repeat("b", 64)

	errDisk = errors.New("disk")
)

// methodsOf are the desktop methods of a connection's server, opened as boot does.
func methodsOf(member *Server) (map[string]envelope.Method, error) {
	server := connect.NewServer()
	member.Register(server)
	opened, err := rpc.Bind(server, invocation.Name, computerv1connect.MemberServiceJoinProcedure,
		computerv1connect.MemberServiceLeaveProcedure, computerv1connect.MemberServiceObserveProcedure)
	return Methods(opened), err
}

// owners are what admits a connection. Without a lifetime there is no root to
// admit to.
type owners struct {
	lifetime capabilityport.LaunchRoot
	fence    capabilityport.ExecutionFence
	patience time.Duration
}

// Session ends with the test where the test does not end it.
func (o owners) Session(t *testing.T, shared map[string]envelope.Method) (map[string]envelope.Method, func()) {
	t.Helper()
	methods, end := Sessions(func() (Membership, Bind) {
		member := lifecyclesvc.New(lifecyclesvc.Deps{
			Gate:     &sync.Mutex{},
			Root:     o.lifetime,
			Fence:    o.fence,
			Timers:   clock.System{},
			Patience: o.patience,
		})
		return member, func(run func(context.Context, lifecyclesvc.Under)) lifecyclesvc.Serving {
			return lifecyclesvc.For(member, run)
		}
	}, methodsOf)(shared)
	t.Cleanup(end)
	return methods, end
}

// product is the owners of one launch root as the core composes them.
type product struct {
	root     string
	lifetime *lifecyclecap.Capability
	fence    *fencecap.Capability
}

func compose(t *testing.T) *product {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err == nil {
		err = os.Chmod(root, 0o700)
	}
	if err != nil {
		t.Fatal(err)
	}
	store, err := fencerepo.New(root)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := lifecyclerepo.New(root)
	if err != nil {
		t.Fatal(err)
	}
	raised := fencecap.New(store, time.Now)
	lifetime, err := lifecyclecap.New(repo, raised)
	if err != nil {
		t.Fatal(err)
	}
	return &product{root, lifetime, raised}
}

// seen is the revision a desktop that is up to date carries.
func (p *product) seen(t *testing.T) connector.StartRevision {
	t.Helper()
	now, err := p.lifetime.Revision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return now
}

func (p *product) prepare(t *testing.T, digest string) {
	t.Helper()
	if err := p.lifetime.Prepare(ctx, capabilityport.LifecyclePrepareParams{
		Digest: digest,
		Seen:   p.seen(t),
	}); err != nil {
		t.Fatal(err)
	}
}

func (p *product) stop(t *testing.T) {
	t.Helper()
	if _, err := p.lifetime.BeginStop(ctx); err != nil {
		t.Fatal(err)
	}
}

func (p *product) confirm() error {
	now, err := p.lifetime.Revision(ctx)
	if err != nil {
		return err
	}
	bounded, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	return p.lifetime.ConfirmStop(bounded, now)
}

func (p *product) raise() error {
	err := p.fence.Raise(ctx, fence.Operation{
		ID:   "summary",
		Task: "task",
	})
	return err
}

// instances counts the member markers on disk.
func (p *product) instances(t *testing.T) int {
	t.Helper()
	entries, err := filepath.Glob(filepath.Join(p.root, "mcp-lifecycle", "active-*"))
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

// connection is one connection over a shared effect whose calls can be held.
type connection struct {
	methods map[string]envelope.Method
	end     func()
	calls   int
	logged  int
	// held is closed by a test to let a held call return.
	entered chan struct{}
	held    chan struct{}
}

func over(t *testing.T, from owners) *connection {
	t.Helper()
	c := &connection{}
	shared := map[string]envelope.Method{
		"computer.workspace.write": {Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
			c.calls++
			if c.held != nil {
				close(c.entered)
				<-c.held
			}
			return &envelope.Outcome{Status: "ok"}, nil
		}},
		"computer.process.start": {
			Concurrent: true,
			Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
				return &envelope.Outcome{Status: "ok"}, nil
			},
		},
		"operation.log.append": {Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
			c.logged++
			return &envelope.Outcome{Status: "ok"}, nil
		}},
	}
	c.methods, c.end = from.Session(t, shared)
	return c
}

func (p *product) owners() owners {
	return owners{
		lifetime: p.lifetime,
		fence:    p.fence,
	}
}

func (p *product) connect(t *testing.T) *connection {
	t.Helper()
	return over(t, p.owners())
}

// call answers "status code" of one call.
func (c *connection) call(t *testing.T, name, operation string, body any) string {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Error(err)
		return ""
	}
	out, err := c.methods[name].Handle(ctx, envelope.Request{
		RequestID:   "request",
		OperationID: operation,
		Body:        raw,
	})
	if err != nil || out == nil {
		t.Errorf("%s: %v", name, err)
		return ""
	}
	return strings.TrimSpace(out.Status + " " + out.Code)
}

func (c *connection) write(t *testing.T) string {
	return c.call(t, "computer.workspace.write", "operation-write", struct{}{})
}

func (c *connection) join(t *testing.T, digest string) string {
	return c.call(t, "computer.member.join", "", map[string]any{"digest": digest})
}

func (c *connection) leave(t *testing.T, unresolved bool) string {
	return c.call(t, "computer.member.leave", "", map[string]any{"effectsUnresolved": unresolved})
}

// hold starts a write and returns once it is under way. The returned function
// lets it end and answers its outcome.
func (c *connection) hold(t *testing.T) func() string {
	t.Helper()
	c.entered, c.held = make(chan struct{}), make(chan struct{})
	answered := make(chan string, 1)
	go func() { answered <- c.write(t) }()
	<-c.entered
	return func() string {
		close(c.held)
		outcome := <-answered
		c.held = nil
		return outcome
	}
}

func expect(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("%q, want %q", got, want)
	}
}

// asked stands for the membership, counts what it is asked and answers as told.
type asked struct {
	calls   int
	command any
	err     error
	stands  bool
}

func (a *asked) ask(command any) error {
	a.calls++
	a.command = command
	return a.err
}

func (a *asked) Admit(_ context.Context, c lifecyclesvc.AdmitCommand) error {
	return a.ask(c)
}

func (a *asked) Depart(_ context.Context, c lifecyclesvc.DepartCommand) error {
	return a.ask(c)
}

func (a *asked) Watch(_ context.Context, q lifecyclesvc.WatchQuery) (*lifecyclesvc.WatchResult, error) {
	return &lifecyclesvc.WatchResult{Stopping: a.stands}, a.ask(q)
}

func served(t *testing.T, member membership) map[string]envelope.Method {
	t.Helper()
	methods, err := methodsOf(New(member))
	if err != nil {
		t.Fatal(err)
	}
	return methods
}

// bodies are one admitted body of each method.
var bodies = map[string]string{
	"computer.member.join":    `{"digest":"` + strings.Repeat("a", 64) + `"}`,
	"computer.member.leave":   `{"effectsUnresolved":true}`,
	"computer.member.observe": `{}`,
}

func TestTheMethodsKeepTheirNamesAndClasses(t *testing.T) {
	methods := served(t, &asked{})
	if !slices.Equal(slices.Sorted(maps.Keys(methods)), slices.Sorted(maps.Keys(bodies))) {
		t.Fatal(methods)
	}
	for name, method := range methods {
		if method.Ahead != (name == "computer.member.observe") || method.Concurrent || method.Shared || method.Settles ||
			method.Lane != (envelope.Lane{}) || method.AfterReply != nil || method.PeerGone != nil {
			t.Error(name, method)
		}
	}
}

// Every answer is spelled as it always was.
func TestTheAnswersKeepTheirJSON(t *testing.T) {
	for _, row := range []struct {
		name    string
		want    string
		stands  bool
		command any
	}{
		{"computer.member.join", `{}`, false, lifecyclesvc.AdmitCommand{Digest: a}},
		{"computer.member.leave", `{}`, false, lifecyclesvc.DepartCommand{EffectsUnresolved: true}},
		{"computer.member.observe", `{"stopping":false}`, false, lifecyclesvc.WatchQuery{}},
		{"computer.member.observe", `{"stopping":true}`, true, lifecyclesvc.WatchQuery{}},
	} {
		member := &asked{stands: row.stands}
		out, err := served(t, member)[row.name].Handle(ctx, envelope.Request{
			RequestID: "request",
			Body:      []byte(bodies[row.name]),
		})
		if err != nil || out.Status != "ok" || out.Code != "" || string(out.Data) != row.want || member.command != row.command {
			t.Error(row.name, out, err, member.command)
		}
	}
}

func TestAnInvalidRequestReachesNoMembership(t *testing.T) {
	member := &asked{}
	for name, method := range served(t, member) {
		for _, r := range []envelope.Request{
			{Body: []byte(bodies[name]), OperationID: "operation"},
			{Body: []byte(`{"other":true}`)}, {Body: []byte(`[]`)}, {Body: []byte(bodies[name] + `{}`)}, {},
		} {
			if out, err := method.Handle(ctx, r); err != nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
				t.Error(name, string(r.Body), out, err)
			}
		}
	}
	if member.calls != 0 {
		t.Fatal("the membership was asked", member.calls)
	}
}

func TestAJoinOrAWaitThatEndedReachesNoMembership(t *testing.T) {
	gone, leave := context.WithCancel(ctx)
	leave()
	member := &asked{}
	methods := served(t, member)
	for _, name := range []string{"computer.member.join", "computer.member.observe"} {
		out, err := methods[name].Handle(gone, envelope.Request{Body: []byte(bodies[name])})
		if err != nil || out.Status != "refused" || out.Code != "COMPUTER_MCP_LIFECYCLE_UNAVAILABLE" {
			t.Error(name, out, err)
		}
	}
	if member.calls != 0 {
		t.Fatal("the membership was asked", member.calls)
	}
}

// A member that said that nothing of it is left has left, though its connection
// closed before it was served: its marker is no history of a crash.
func TestADepartureIsServedAfterItsCallerIsGone(t *testing.T) {
	p := compose(t)
	p.prepare(t, a)
	c := p.connect(t)
	expect(t, c.join(t, a), "ok")
	gone, leave := context.WithCancel(ctx)
	leave()
	out, err := c.methods["computer.member.leave"].Handle(gone, envelope.Request{
		RequestID: "request",
		Body:      []byte(`{"effectsUnresolved":false}`),
	})
	if err != nil || out.Status != "ok" {
		t.Fatal(out, err)
	}
	c.end()
	if left := p.instances(t); left != 0 {
		t.Fatal("markers", left)
	}
}
