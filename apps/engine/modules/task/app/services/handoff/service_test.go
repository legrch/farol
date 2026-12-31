package handoff

// The journal, the profile lifetime and the Task service are the real ones. The
// Codex client, the publication and the revision reader are scripted, so nothing
// here says anything about a real Codex.
import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	ownersvc "github.com/legrch/farol/apps/engine/modules/task/app/services/owner"
	projectdomain "github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

// engine is one run of the fixture with the ports the service is composed over.
type engine struct {
	*handofffixture.Engine
	parts  capability.HandoffParts
	rights task.HandoffRights
	// within ends a look.
	within func(context.Context, time.Time) (context.Context, context.CancelFunc)
}

// composed takes the ports of a run of the fixture.
func composed(run *handofffixture.Engine) *engine {
	run.T.Helper()
	return &engine{Engine: run, rights: task.HandoffRights{See: true, Create: true, Control: true},
		parts: capability.HandoffParts{Origin: run.Grant.Origin, Journal: run.Records, Lifetime: run.Served, Access: run.Access, Observation: run.Observation, Projects: run.Agency, Effects: run.Effects},
		// The engine's clock stands still, so a look ends after its share of it.
		within: run.Within}
}

func start(t *testing.T) *engine { t.Helper(); return composed(handofffixture.Start(t)) }
func (e *engine) run(g capability.HandoffGrant) *engine {
	e.T.Helper()
	return composed(e.Engine.Run(g))
}
func (e *engine) restart() *engine { e.T.Helper(); return composed(e.Engine.Restart()) }

// leaseEnd is until when the lease of an engine's slot stands.
var leaseEnd = time.Now().Add(time.Hour)

// slot is a connector slot whose lease asks caller. One without a caller may ask
// nothing and names no task.
func (e *engine) slot(caller capability.HandoffCaller) capability.HandoffSlot {
	asking := func(ctx context.Context) error {
		if caller == nil {
			return task.ErrUnavailable
		}
		return caller(ctx)
	}
	lease := func(context.Context) (time.Time, func(context.Context) error, error) { return leaseEnd, asking, nil }
	slot := capability.HandoffSlot{Read: lease, Write: lease,
		Published: func(context.Context) error {
			if caller == nil {
				return task.ErrUnavailable
			}
			return nil
		},
		Stopped: func(context.Context) func(context.Context) bool {
			return func(context.Context) bool { return false }
		}}
	if e.Project != nil {
		slot.Project = func(ctx context.Context, project projectdomain.AgentProject) (bool, error) {
			return e.Project(ctx, project)
		}
	}
	return slot
}

// over is the service of the engine for one slot.
func (e *engine) over(slot capability.HandoffSlot) *Service {
	return New(Dependencies{Rights: e.rights, Run: &handofffixture.Run{Parts: &e.parts}, Grants: e.Saved, Budget: handofffixture.Deadlines(), Revisions: e, Clock: e,
		WithDeadline: func(ctx context.Context, end time.Time) (context.Context, context.CancelFunc) {
			// The lease of the slot stands: only a look is cut short.
			if end.Equal(leaseEnd) {
				return context.WithCancel(ctx)
			}
			return e.within(ctx, end)
		}, Slot: slot})
}

// call is the service as one caller asks it.
func (e *engine) call(caller capability.HandoffCaller) *Service { return e.over(e.slot(caller)) }

// sending is the service of a slot that always may ask, whose changes ask caller
// where they are stored and sent.
func (e *engine) sending(caller capability.HandoffCaller) *Service {
	parts := e.parts
	parts.Effects = substituted{parts.Effects, caller}
	over := *e
	over.parts = parts
	return over.call(handofffixture.Allowed)
}

// substituted puts its caller in the place of the party's.
type substituted struct {
	capability.HandoffEffects
	caller capability.HandoffCaller
}

func (a substituted) Follow(ctx context.Context, by capability.HandoffParty, effect capability.HandoffEffect) (task.Receipt, error) {
	by.Caller = a.caller
	return a.HandoffEffects.Follow(ctx, by, effect)
}

func (a substituted) Stop(ctx context.Context, by capability.HandoffParty, effect capability.HandoffEffect) (capability.HandoffStopped, error) {
	by.Caller = a.caller
	return a.HandoffEffects.Stop(ctx, by, effect)
}

func creating(operation string) CreateCommand {
	return CreateCommand{OperationID: operation, DeadlineMillis: deadline(), ProjectID: handofffixture.ProjectID(handofffixture.Grant().Selection.Binding()), ExpectedRevision: handofffixture.Head, Message: "do the work"}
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
	return MessageCommand{OperationID: operation, DeadlineMillis: deadline(), TaskID: taskID, DispatchID: dispatchID, Message: "and this"}
}

// switchedOff takes everything from the connector: no right and no route.
func (e *engine) switchedOff() *engine { e.SwitchedOff(); return e }

// owner is the service of the owner over the same run.
func (e *engine) owner(ways capability.HandoffOwners) *ownersvc.Service {
	return ownersvc.New(ownersvc.Dependencies{Run: &handofffixture.Run{Parts: &e.parts}, Ways: ways, Budget: handofffixture.Deadlines(), Clock: e})
}

func pressing(taskID, operation string) ownersvc.StopCommand {
	return ownersvc.StopCommand{OperationID: operation, DeadlineMillis: deadline(), TaskID: taskID, DispatchID: "op"}
}

const named = "t-0123456789abcdef01234567"

func deadline() string {
	return strconv.FormatInt(time.Now().Add(15*time.Second).UnixMilli(), 10)
}

type wall struct{}

func (wall) Now() time.Time { return time.Now() }

// recorded is the fixture's access and effects, with what a test put in their
// way: a change and a catalogue answer what the test put there, after during.
type recorded struct {
	capability.HandoffAccess
	capability.HandoffEffects
	during  func(capability.HandoffCaller)
	err     error
	called  int
	message string
	// project is asked with the folder right that a create came with.
	project func(capability.ProjectAccess)
}

func (r *recorded) ask(caller capability.HandoffCaller) error {
	r.called++
	if r.during != nil {
		r.during(caller)
	}
	return r.err
}

// Offers is what a catalogue asks of each listed project.
func (r *recorded) Offers(_ context.Context, by capability.HandoffParty, _ projectdomain.Candidate) (bool, error) {
	err := r.ask(by.Caller)
	return err == nil, err
}

func (r *recorded) Create(_ context.Context, by capability.HandoffParty, c capability.HandoffCreation) (string, task.Receipt, error) {
	r.message = strings.Join([]string{"create", c.OperationID, c.ProjectID, c.Revision, c.Message}, " ")
	if r.project != nil {
		r.project(by.Project)
	}
	return named, task.Receipt{}, r.ask(by.Caller)
}

func (r *recorded) Follow(_ context.Context, by capability.HandoffParty, c capability.HandoffEffect) (task.Receipt, error) {
	verb := "message"
	if c.Action == task.Continue {
		verb = "continue"
	}
	r.message = strings.Join([]string{verb, c.OperationID, c.TaskID, c.DispatchID, c.Message}, " ")
	if r.project != nil {
		r.project(by.Project)
	}
	return task.Receipt{}, r.ask(by.Caller)
}

func (r *recorded) Stop(_ context.Context, by capability.HandoffParty, c capability.HandoffEffect) (capability.HandoffStopped, error) {
	r.message = strings.Join([]string{"stop", c.OperationID, c.TaskID, c.DispatchID}, " ")
	return capability.HandoffStopped{}, r.ask(by.Caller)
}

// waiting is a change and a status that wait for a Codex that does not answer.
type waiting struct {
	capability.HandoffAccess
	capability.HandoffEffects
	began chan struct{}
}

func (w waiting) Create(ctx context.Context, _ capability.HandoffParty, _ capability.HandoffCreation) (string, task.Receipt, error) {
	execution, cancel := handofffixture.Deadlines().Execution(ctx)
	defer cancel()
	close(w.began)
	<-execution.Done()
	if ctx.Err() != nil {
		return "", task.Receipt{}, task.ErrUnavailable // Nothing could be settled any more.
	}
	return named, task.Receipt{State: task.Uncertain}, nil
}

// Follow is one whose intent was not stored yet.
func (w waiting) Follow(ctx context.Context, _ capability.HandoffParty, _ capability.HandoffEffect) (task.Receipt, error) {
	execution, cancel := handofffixture.Deadlines().Execution(ctx)
	defer cancel()
	close(w.began)
	<-execution.Done()
	return task.Receipt{}, task.ErrUnavailable
}

func (w waiting) Reading(ctx context.Context, _ capability.HandoffParty, _ task.Binding) (*capability.HandoffGrant, error) {
	close(w.began)
	<-ctx.Done()
	return nil, task.ErrUnavailable
}

// granting is the saved route of a test, under the sandbox it names.
type granting struct {
	route   capability.HandoffGrants
	sandbox string
	err     error
	asked   int
}

func (g *granting) Current(ctx context.Context) (*capability.HandoffGrant, error) {
	g.asked++
	if g.err != nil {
		return nil, g.err
	}
	grant, err := g.route.Current(ctx)
	if err != nil {
		return nil, err
	}
	grant.Sandbox = g.sandbox
	return grant, nil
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

// serving is a service over a scripted run, whose parts are the fixture's.
type serving struct {
	e       *handofffixture.Engine
	ran     *handofffixture.Run
	ops     *recorded
	grants  *granting
	slotted *slotted
	d       Dependencies
}

func served(t *testing.T, rights task.HandoffRights) *serving {
	t.Helper()
	e := handofffixture.Start(t)
	s := &serving{e: e, ops: &recorded{HandoffAccess: e.Access, HandoffEffects: e.Effects}, grants: &granting{route: e.Saved, sandbox: "workspace-write"}, slotted: &slotted{}}
	s.ran = &handofffixture.Run{Parts: &capability.HandoffParts{Origin: e.Grant.Origin, Journal: e.Records, Lifetime: e.Served, Access: s.ops, Observation: e.Observation, Projects: e.Agency, Effects: s.ops}}
	s.d = Dependencies{Rights: rights, Run: s.ran, Grants: s.grants, Budget: handofffixture.Deadlines(), Revisions: e, Clock: e,
		// The pause is that of no reader here.
		WithDeadline: e.Compressed(10 * time.Second)}
	return s
}

func (s *serving) over(slot capability.HandoffSlot) *Service {
	d := s.d
	d.Slot = slot
	return New(d)
}

func (s *serving) connector() *Service { return s.over(s.slotted.slot()) }

func (s *serving) create() error {
	_, err := s.connector().Create(context.Background(), CreateCommand{OperationID: "operation", DeadlineMillis: deadline(), ProjectID: handofffixture.ProjectID(handofffixture.Grant().Selection.Binding()), ExpectedRevision: handofffixture.Head, Message: "do the work"})
	return err
}

func (s *serving) catalogue() error {
	_, err := s.connector().Catalogue(context.Background(), CatalogueQuery{})
	return err
}

// changes make each change of a task with what names it.
var changes = map[string]func(context.Context, *Service) (any, error){
	"create": func(ctx context.Context, c *Service) (any, error) {
		return c.Create(ctx, CreateCommand{OperationID: "operation", DeadlineMillis: deadline(), ProjectID: handofffixture.ProjectID(handofffixture.Grant().Selection.Binding()), ExpectedRevision: handofffixture.Head, Message: "do the work"})
	},
	"message": func(ctx context.Context, c *Service) (any, error) {
		return c.Message(ctx, MessageCommand{OperationID: "operation", DeadlineMillis: deadline(), TaskID: named, DispatchID: "dispatch", Message: "go on"})
	},
	"continue": func(ctx context.Context, c *Service) (any, error) {
		return c.Continue(ctx, ContinueCommand{OperationID: "operation", DeadlineMillis: deadline(), TaskID: named, DispatchID: "dispatch", Message: "go on"})
	},
	"stop": func(ctx context.Context, c *Service) (any, error) {
		return c.Stop(ctx, StopCommand{OperationID: "operation", DeadlineMillis: deadline(), TaskID: named, DispatchID: "dispatch"})
	},
}

func TestANilServiceHasNoRights(t *testing.T) {
	if rights := Rights(nil); rights != (task.HandoffRights{}) {
		t.Fatal(rights)
	}
	want := task.HandoffRights{See: true, Create: true}
	if rights := Rights(served(t, want).connector()); rights != want {
		t.Fatal(rights)
	}
}

func TestNewNeedsEveryPort(t *testing.T) {
	s := served(t, task.HandoffRights{See: true})
	whole := s.d
	whole.Slot = s.slotted.slot()
	if New(whole) == nil {
		t.Fatal("not composed")
	}
	for name, missing := range map[string]func(*Dependencies){
		"sight":     func(d *Dependencies) { d.Rights.See = false },
		"run":       func(d *Dependencies) { d.Run = nil },
		"grants":    func(d *Dependencies) { d.Grants = nil },
		"budget":    func(d *Dependencies) { d.Budget = nil },
		"revisions": func(d *Dependencies) { d.Revisions = nil },
		"clock":     func(d *Dependencies) { d.Clock = nil },
		"deadline":  func(d *Dependencies) { d.WithDeadline = nil },
		"slot":      func(d *Dependencies) { d.Slot = capability.HandoffSlot{} },
	} {
		d := whole
		missing(&d)
		if New(d) != nil {
			t.Fatal("composed without", name)
		}
	}
}

func TestNothingIsServedWithoutTheRightToSee(t *testing.T) {
	for name, rights := range map[string]task.HandoffRights{"off": {}, "control alone": {Control: true}} {
		s := served(t, rights)
		if c := s.connector(); c != nil || Rights(c) != (task.HandoffRights{}) || s.ran.Asked != 0 {
			t.Fatal(name, "served")
		}
	}
}

// A change taken before the end of the run may still wait to be sent. It then
// sends nothing: no work starts under a Quit. A stop goes on, for it ends work.
func TestAChangeThatWaitsSendsNothingOnceTheRunEnds(t *testing.T) {
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			s := served(t, task.HandoffRights{See: true, Control: true})
			inside, resume := make(chan struct{}), make(chan struct{})
			release := sync.OnceFunc(func() { close(resume) })
			t.Cleanup(release)
			var before, after error
			s.ops.during = func(caller capability.HandoffCaller) {
				before = caller(context.Background())
				close(inside)
				<-resume
				after = caller(context.Background())
			}
			answered := make(chan struct{})
			go func() {
				defer close(answered)
				_, _ = change(context.Background(), s.connector())
			}()
			<-inside
			s.ran.Ended.Store(true)
			release()
			<-answered
			var want error
			if name != "stop" {
				want = task.ErrUnavailable
			}
			if before != nil || !errors.Is(after, want) {
				t.Fatal(before, after)
			}
		})
	}
}

// Either end may begin while the lease is asked for the last time before a change is
// sent. A stop outlives only the end of the run.
func TestAnEndDuringTheLastCheckSendsNothing(t *testing.T) {
	for name, change := range changes {
		for ending, begin := range map[string]func(*serving){
			"run":       func(s *serving) { s.ran.Ended.Store(true) },
			"connector": func(s *serving) { s.slotted.stopped.Store(true) },
		} {
			t.Run(name+" "+ending, func(t *testing.T) {
				s := served(t, task.HandoffRights{See: true, Control: true})
				var last error
				s.ops.during = func(caller capability.HandoffCaller) {
					s.slotted.asked = sync.OnceFunc(func() { begin(s) })
					last = caller(context.Background())
				}
				_, _ = change(context.Background(), s.connector())
				var want error
				if name != "stop" || ending == "connector" {
					want = task.ErrUnavailable
				}
				if last != want {
					t.Fatal(last)
				}
			})
		}
	}
}

func TestSightGivesOnlyReadsAndControlAddsTheChanges(t *testing.T) {
	seen, controlled := served(t, task.HandoffRights{See: true}), served(t, task.HandoffRights{See: true, Control: true})
	if r := Rights(seen.connector()); !r.See || r.Controls() {
		t.Fatal("sight", r)
	}
	if r := Rights(controlled.connector()); !r.See || !r.Controls() {
		t.Fatal("control", r)
	}
	if seen.ran.Asked != 0 || controlled.ran.Asked != 0 || len(seen.slotted.kinds) != 0 {
		t.Fatal("composing a slot opened the lifetime or took a lease")
	}
	for name, without := range map[string]func(*capability.HandoffSlot){
		"project": func(s *capability.HandoffSlot) { s.Project = nil },
		"read":    func(s *capability.HandoffSlot) { s.Read = nil }, "write": func(s *capability.HandoffSlot) { s.Write = nil },
		"publication": func(s *capability.HandoffSlot) { s.Published = nil }, "stop": func(s *capability.HandoffSlot) { s.Stopped = nil },
	} {
		slot := controlled.slotted.slot()
		without(&slot)
		if Rights(controlled.over(slot)).See {
			t.Fatal("served without", name)
		}
	}
}

func TestEveryReadReachesItsOperation(t *testing.T) {
	s := served(t, task.HandoffRights{See: true, Create: true})
	id := s.e.Created("op")
	c, ctx := s.connector(), context.Background()
	if out, err := c.Catalogue(ctx, CatalogueQuery{}); err != nil || len(out.Projects) != 1 || s.ops.called != 1 {
		t.Fatal(out, err)
	}
	if out, err := c.List(ctx, ListQuery{Limit: 5, Cursor: "after"}); err != nil || len(out.Rows) != 1 || out.Rows[0].TaskID != id {
		t.Fatal(out, err)
	}
	s.ops.HandoffAccess = s.e.Access
	for _, asked := range []bool{true, false} {
		if out, err := c.Status(ctx, StatusQuery{TaskID: id, IncludeEvidence: asked}); err != nil || out.Row.TaskID != id || (out.EvidenceState != "") != asked {
			t.Fatal(out, err)
		}
	}
	if out, err := c.Result(ctx, ResultQuery{TaskID: id, DispatchID: "op"}); err != nil || out.TaskID != id || out.DispatchID != "op" {
		t.Fatal(out, err)
	}
	if out, err := c.Operation(ctx, OperationQuery{OperationID: "op"}); err != nil || out.OperationID != "op" {
		t.Fatal(out, err)
	}
	if s.ran.Opens != 1 || s.ran.Asked != 6 {
		t.Fatal("the lifetime opened", s.ran.Opens, s.ran.Asked)
	}
}

func TestEveryChangeReachesItsOperation(t *testing.T) {
	for name, told := range map[string]string{
		"create":   "create operation " + handofffixture.ProjectID(handofffixture.Grant().Selection.Binding()) + " " + handofffixture.Head + " do the work",
		"message":  "message operation " + named + " dispatch go on",
		"continue": "continue operation " + named + " dispatch go on",
		"stop":     "stop operation " + named + " dispatch",
	} {
		s := served(t, task.HandoffRights{See: true, Control: true})
		if _, err := changes[name](context.Background(), s.connector()); err != nil || s.ops.message != told {
			t.Fatal(name, err, s.ops.message)
		}
	}
}

func TestAChangeOutOfTimeReachesNothing(t *testing.T) {
	s := served(t, task.HandoffRights{See: true, Control: true})
	for name, millis := range map[string]string{"passed": "1", "too far": "99999999999999", "nothing": ""} {
		if out, err := s.connector().Create(context.Background(), CreateCommand{OperationID: "operation", DeadlineMillis: millis}); out != nil || !errors.Is(err, task.ErrInvalid) {
			t.Fatal(name, out, err)
		}
	}
	// One whose call had ended is not a request that does not read.
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := changes["create"](ended, s.connector()); err != task.ErrUnavailable {
		t.Fatal(err)
	}
	if s.ran.Asked != 0 || s.ops.called != 0 || len(s.slotted.kinds) != 0 || s.grants.asked != 0 {
		t.Fatal("something ran", s.ran.Asked, s.ops.called, s.slotted.kinds)
	}
}

func TestACallNeedsItsLeaseAndItsPublication(t *testing.T) {
	for name, withdraw := range map[string]func(*slotted){
		"lease refused": func(c *slotted) { c.refused.Store(true) },
		"lease ended":   func(c *slotted) { c.expired.Store(true) },
		"withdrawn":     func(c *slotted) { c.withdrawn.Store(true) },
		"stopped":       func(c *slotted) { c.stopped.Store(true) },
	} {
		s := served(t, task.HandoffRights{See: true, Control: true})
		withdraw(s.slotted)
		if read, change := s.catalogue(), s.create(); read != task.ErrUnavailable || change != task.ErrUnavailable {
			t.Fatal(name, read, change)
		}
		if s.ran.Asked != 0 || s.ops.called != 0 {
			t.Fatal(name, "reached the lifetime", s.ran.Asked, s.ops.called)
		}
	}
}

// Reading the grant may make the scratch folder, so a change asks first whether
// its publication still names a task.
func TestAChangeAsksThePublicationBeforeItReadsTheGrant(t *testing.T) {
	s := served(t, task.HandoffRights{See: true, Control: true})
	s.slotted.withdrawn.Store(true)
	if err := s.create(); err != task.ErrUnavailable {
		t.Fatal(err)
	}
	if s.grants.asked != 0 || len(s.slotted.kinds) != 0 || s.ran.Asked != 0 {
		t.Fatal("a withdrawn publication was followed by", s.grants.asked, s.slotted.kinds, s.ran.Asked)
	}
}

func TestWithdrawalDuringACallWithholdsTheAnswer(t *testing.T) {
	for name, c := range map[string]struct {
		err, want error
		effect    bool
	}{
		"a read":              {nil, task.ErrUnavailable, false},
		"a refused read":      {task.ErrNotFound, task.ErrUnavailable, false},
		"a read gone unknown": {task.ErrUnknown, task.ErrUnknown, false},
		"a stored create":     {nil, task.ErrUnknown, true},
		"an unknown create":   {task.ErrUnknown, task.ErrUnknown, true},
		// A repeat of a stored create can be answered with a refusal.
		"a refused create":       {task.ErrIdentity, task.ErrUnknown, true},
		"a create held by other": {capability.ErrHandoffHeld, capability.ErrHandoffHeld, true},
	} {
		for how, withdraw := range map[string]func(*slotted){
			"lease": func(s *slotted) { s.expired.Store(true) }, "publication": func(s *slotted) { s.withdrawn.Store(true) },
		} {
			s := served(t, task.HandoffRights{See: true, Control: true})
			s.ops.err = c.err
			s.ops.during = func(caller capability.HandoffCaller) {
				if err := caller(context.Background()); err != nil {
					t.Fatal(name, how, "refused before the change", err)
				}
				withdraw(s.slotted)
				if err := caller(context.Background()); err != task.ErrUnavailable {
					t.Fatal(name, how, "the service was not told", err)
				}
			}
			var out any
			var err error
			if c.effect {
				made, failed := s.connector().Create(context.Background(), CreateCommand{OperationID: "operation", DeadlineMillis: deadline()})
				out, err = made == nil, failed
			} else {
				found, failed := s.connector().Catalogue(context.Background(), CatalogueQuery{})
				out, err = found == nil, failed
			}
			if err != c.want || out != true {
				t.Fatal(name, how, err)
			}
		}
	}
}

// A start always takes the write lease; any other change takes the one that the
// saved route asks for.
func TestAChangeTakesAWriteLeaseUnlessTheRouteOnlyReads(t *testing.T) {
	for name, c := range map[string]struct {
		grants granting
		kind   string
	}{
		"writes":    {granting{sandbox: "workspace-write"}, "write"},
		"reads":     {granting{sandbox: "read-only"}, "read"},
		"not known": {granting{err: errors.New("unread")}, "write"},
	} {
		s := served(t, task.HandoffRights{See: true, Control: true})
		s.grants.sandbox, s.grants.err = c.grants.sandbox, c.grants.err
		_, followed := changes["message"](context.Background(), s.connector())
		if change, read := s.create(), s.catalogue(); followed != nil || change != nil || read != nil || !slices.Equal(s.slotted.kinds, []string{c.kind, "write", "read"}) {
			t.Fatal(name, followed, change, read, s.slotted.kinds)
		}
	}
}

// An owner's Stop ends the wait for Codex. What is stored is still told, and a
// read is over.
func TestAStopEndsTheWaitForCodex(t *testing.T) {
	for name, c := range map[string]struct {
		call func(context.Context, *Service, string) (any, error)
		want error
	}{
		"create": {func(ctx context.Context, c *Service, _ string) (any, error) {
			return changes["create"](ctx, c)
		}, nil},
		"message": {func(ctx context.Context, c *Service, _ string) (any, error) {
			return changes["message"](ctx, c)
		}, task.ErrUnavailable},
		"status": {func(ctx context.Context, c *Service, id string) (any, error) {
			return c.Status(ctx, StatusQuery{TaskID: id})
		}, task.ErrUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			s := served(t, task.HandoffRights{See: true, Control: true})
			id := s.e.Created("op")
			held := waiting{s.e.Access, s.e.Effects, make(chan struct{})}
			s.ran.Parts.Access, s.ran.Parts.Effects = held, held
			over, answered := make(chan struct{}), make(chan error, 1)
			go func() {
				out, err := c.call(budget.Ending(context.Background(), over), s.connector(), id)
				if made, ok := out.(*CreateResult); err == nil && (!ok || made.Receipt.State != task.Uncertain) {
					err = errors.New("another answer")
				}
				answered <- err
			}()
			<-held.began
			s.slotted.stopped.Store(true)
			close(over)
			select {
			case err := <-answered:
				if err != c.want {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the call outlived the Stop")
			}
		})
	}
}

func TestStartLaunchServesNoFurtherChanges(t *testing.T) {
	s := served(t, task.HandoffRights{See: true, Create: true})
	c := s.connector()
	if r := Rights(c); !r.Creates() || r.Controls() || s.create() != nil {
		t.Fatal("start was not selected independently")
	}
	for _, name := range []string{"message", "continue", "stop"} {
		if _, err := changes[name](context.Background(), c); err != task.ErrUnsupported {
			t.Fatal(name, err)
		}
	}
	if s.ops.called != 1 {
		t.Fatal(s.ops.called)
	}
}

func TestReadLeaseCannotCarryAChangedSandbox(t *testing.T) {
	s := served(t, task.HandoffRights{See: true, Control: true})
	s.grants.sandbox = "read-only"
	s.ops.project = func(project capability.ProjectAccess) {
		for _, sandbox := range []string{"read-only", "workspace-write"} {
			ok, err := project(context.Background(), projectdomain.AgentProject{Sandbox: sandbox})
			if ok != (sandbox == "read-only") || (err == nil) != ok {
				t.Fatal(sandbox, ok, err)
			}
		}
	}
	if _, err := changes["message"](context.Background(), s.connector()); err != nil || !slices.Equal(s.slotted.kinds, []string{"read"}) {
		t.Fatal(err, s.slotted.kinds)
	}
}

// How often the caller is asked is how many places may still keep a change back
// or withhold an answer.
func TestEachOperationAsksItsCallerAsOftenAsBefore(t *testing.T) {
	e := start(t)
	asked := 0
	slot := e.slot(handofffixture.Allowed)
	// Every ask of the caller reads the publication of the slot once, and the slot
	// asks on its own before and after an operation.
	slot.Published = func(context.Context) error { asked++; return nil }
	call := e.over(slot)
	ctx, id := context.Background(), e.TaskID("op")
	for _, step := range []struct {
		name string
		want int
		ask  func() error
	}{
		{"create", 12, func() error { _, err := call.Create(ctx, creating("op")); return err }},
		{"status", 6, func() error { _, err := call.Status(ctx, StatusQuery{TaskID: id}); return err }},
		{"message", 11, func() error { _, err := call.Message(ctx, following(id, "op", "steer")); return err }},
		{"continue", 11, func() error {
			e.Codex.End("op", task.Completed, "")
			_, err := call.Continue(ctx, ContinueCommand(following(id, "op", "next")))
			return err
		}},
		{"stop", 13, func() error { _, err := call.Stop(ctx, stopping(id, "next", "stop")); return err }},
	} {
		asked = 0
		if err := step.ask(); err != nil || asked != step.want {
			t.Fatal(step.name, asked, err)
		}
	}
}

func TestACallWithoutACallerReadsNothing(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.Reads = 0
	call, ctx, stored := e.call(nil), context.Background(), e.Bytes()
	failed := func(_ any, err error) error { return err }
	for name, err := range map[string]error{
		"catalogue": failed(call.Catalogue(ctx, CatalogueQuery{})),
		"list":      failed(call.List(ctx, ListQuery{})),
		"status":    failed(call.Status(ctx, StatusQuery{TaskID: id})),
		"result":    failed(call.Result(ctx, ResultQuery{TaskID: id, DispatchID: "op"})),
		"operation": failed(call.Operation(ctx, OperationQuery{OperationID: "op"})),
		"create":    failed(call.Create(ctx, creating("next"))),
		"message":   failed(call.Message(ctx, following(id, "op", "steer"))),
		"continue":  failed(call.Continue(ctx, ContinueCommand(following(id, "op", "next")))),
		"stop":      failed(call.Stop(ctx, stopping(id, "op", "stop"))),
	} {
		if err != task.ErrUnavailable {
			t.Error(name, err)
		}
	}
	if e.Reads != 0 || e.Codex.Sent() != 1 || !bytes.Equal(stored, e.Bytes()) {
		t.Fatal("something was read, stored or sent", e.Reads)
	}
}
