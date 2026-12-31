package handoff

// The journal, the profile lifetime and the Task service are the real ones. The
// Codex client, the publication and the revision reader are scripted, so nothing
// here says anything about a real Codex.
import (
	"context"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	projectdomain "github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/pkg/id"
	"github.com/legrch/farol/tests/support/handofffixture"
)

// engine is one run of the fixture with the service composed over it.
type engine struct {
	*handofffixture.Engine
	*Service
}

// composed puts the service over a run of the fixture.
func composed(run *handofffixture.Engine) *engine {
	run.T.Helper()
	s, err := New(Dependencies{Origin: run.Grant.Origin, Journal: run.Records, Lifetime: run.Served, Grants: run.Saved, Access: run.Access, Observation: run.Observation, Revisions: run, IDs: id.Random{}, Clock: run})
	if err != nil {
		run.T.Fatal(err)
	}
	s.rights = Rights{See: true, Create: true, Control: true}
	// The engine's clock stands still, so a look ends after its share of it.
	s.within = run.Within
	return &engine{run, s}
}

func start(t *testing.T) *engine { t.Helper(); return composed(handofffixture.Start(t)) }
func (e *engine) run(g capability.HandoffGrant) *engine {
	e.T.Helper()
	return composed(e.Engine.Run(g))
}
func (e *engine) restart() *engine { e.T.Helper(); return composed(e.Engine.Restart()) }
func (e *engine) call(caller capability.HandoffCaller) oneCall {
	return forCaller(e.Service, e.Party(caller))
}

func creating(operation string) CreateCommand {
	return CreateCommand{OperationID: operation, ProjectID: "project", ExpectedRevision: handofffixture.Head, Message: "do the work"}
}
func (e *engine) created(operation string) string {
	e.T.Helper()
	before := e.Codex.Sent()
	out, err := e.call(handofffixture.Allowed).Create(context.Background(), creating(operation))
	if err != nil || !out.Accepted || out.Receipt.State != task.Known || out.DispatchID != operation {
		e.T.Fatal("create", out, err)
	}
	if e.Codex.Sent() == before {
		return out.TaskID
	}
	if err := e.Codex.Report(operation, task.ExecutionEvent{EventID: "tool", Kind: task.ToolStarted, ItemID: "item"}); err != nil {
		e.T.Fatal("the running turn lost its connection", err)
	}
	return out.TaskID
}
func (e *engine) status(taskID string) *StatusResult {
	e.T.Helper()
	out, err := e.call(handofffixture.Allowed).Status(context.Background(), StatusQuery{TaskID: taskID})
	if err != nil {
		e.T.Fatal("status", err)
	}
	return out
}
func (e *engine) rows() []Row {
	e.T.Helper()
	out, err := e.call(handofffixture.Allowed).List(context.Background(), ListQuery{})
	if err != nil {
		e.T.Fatal("list", err)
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

// switchedOff takes everything from the connector: no right and no route.
func (e *engine) switchedOff() *engine { e.SwitchedOff(); return e }

func (e *engine) owner(ways capability.HandoffOwners) *ownerCalls {
	e.T.Helper()
	o, err := newOwner(e.d, ways)
	if err != nil {
		e.T.Fatal(err)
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
	execution, cancel := handofffixture.Deadlines().Execution(ctx)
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
	execution, cancel := handofffixture.Deadlines().Execution(ctx)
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
	return RunDependencies{Rights: Rights{See: true}, Grants: &granting{}, Open: unopened, Budget: handofffixture.Deadlines(), Clock: wall{}, WithDeadline: context.WithDeadline,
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
	_, err := s.connector().Create(context.Background(), CreateCommand{OperationID: "operation", DeadlineMillis: deadline(), ProjectID: "project", ExpectedRevision: handofffixture.Head, Message: "do the work"})
	return err
}

func (s *serving) catalogue() error {
	_, err := s.connector().Catalogue(context.Background(), CatalogueQuery{})
	return err
}

// changes make each change of a task with what names it.
var changes = map[string]func(context.Context, *Connector) (any, error){
	"create": func(ctx context.Context, c *Connector) (any, error) {
		return c.Create(ctx, CreateCommand{OperationID: "operation", DeadlineMillis: deadline(), ProjectID: "project", ExpectedRevision: handofffixture.Head, Message: "do the work"})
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
