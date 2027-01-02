package handoff

// The journal, the profile lifetime and the Task service are the real ones. The
// Codex client, the publication and the revision reader are scripted, so nothing
// here says anything about a real Codex.
import (
	"bytes"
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

	budgetcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	ownersvc "github.com/legrch/farol/apps/engine/modules/task/app/services/owner"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

// engine is one run of the fixture with the ports the service is composed over.
type engine struct {
	*handofffixture.Engine
	parts  capabilityport.HandoffParts
	rights task.HandoffRights
	// within ends a look.
	within func(context.Context, time.Time) (context.Context, context.CancelFunc)
}

// composed takes the ports of a run of the fixture.
func composed(run *handofffixture.Engine) *engine {
	run.T.Helper()
	return &engine{
		Engine: run,
		rights: task.HandoffRights{
			See:     true,
			Create:  true,
			Control: true,
		},
		parts: capabilityport.HandoffParts{
			Origin:      run.Grant.Origin,
			Journal:     run.Records,
			Lifetime:    run.Served,
			Access:      run.Access,
			Observation: run.Observation,
			Projects:    run.Agency,
			Effects:     run.Effects,
		},
		// The engine's clock stands still, so a look ends after its share of it.
		within: run.Within,
	}
}

func start(t *testing.T) *engine { t.Helper(); return composed(handofffixture.Start(t)) }
func (e *engine) run(g capabilityport.HandoffGrant) *engine {
	e.T.Helper()
	return composed(e.Engine.Run(g))
}
func (e *engine) restart() *engine { e.T.Helper(); return composed(e.Engine.Restart()) }

// leaseEnd is until when the lease of an engine's slot stands.
var leaseEnd = time.Now().Add(time.Hour)

// lent is the access to a slot, each answer of which a case may replace.
type lent struct {
	admit     func(context.Context, publication.AgentProject) (bool, error)
	read      func(context.Context) (*capabilityport.HandoffLease, error)
	write     func(context.Context) (*capabilityport.HandoffLease, error)
	published func(context.Context) error
	stopped   func(context.Context) func(context.Context) bool
}

func (l *lent) AdmitProject(ctx context.Context, project publication.AgentProject) (bool, error) {
	return l.admit(ctx, project)
}

func (l *lent) LendRead(ctx context.Context) (*capabilityport.HandoffLease, error) {
	return l.read(ctx)
}

func (l *lent) LendWrite(ctx context.Context) (*capabilityport.HandoffLease, error) {
	return l.write(ctx)
}

func (l *lent) Published(ctx context.Context) error {
	return l.published(ctx)
}

func (l *lent) Stopped(call context.Context) func(context.Context) bool {
	return l.stopped(call)
}

// slot is a connector slot whose lease asks caller. One without a caller may ask
// nothing and names no task.
func (e *engine) slot(caller capabilityport.HandoffCaller) capabilityport.HandoffSlot {
	asking := func(ctx context.Context) error {
		if caller == nil {
			return domain.ErrUnavailable
		}
		return caller(ctx)
	}
	lease := func(context.Context) (*capabilityport.HandoffLease, error) {
		return &capabilityport.HandoffLease{
			Deadline: leaseEnd,
			Current:  asking,
		}, nil
	}
	// An engine whose participant has no right to the folders lends no access.
	if e.Project == nil {
		return capabilityport.HandoffSlot{Client: task.ChatGPT}
	}
	return capabilityport.HandoffSlot{
		Client: task.ChatGPT,
		Access: &lent{
			admit: func(ctx context.Context, project publication.AgentProject) (bool, error) {
				return e.Project(ctx, project)
			},
			read:  lease,
			write: lease,
			published: func(context.Context) error {
				if caller == nil {
					return domain.ErrUnavailable
				}
				return nil
			},
			stopped: func(context.Context) func(context.Context) bool {
				return func(context.Context) bool { return false }
			},
		},
	}
}

// over is the service of the engine for one slot.
func (e *engine) over(slot capabilityport.HandoffSlot) *Service {
	return New(Deps{
		Rights:    e.rights,
		Run:       &handofffixture.Run{Parts: &e.parts},
		Grants:    e.Saved,
		Budget:    handofffixture.Deadlines(),
		Revisions: e,
		Clock:     e,
		Deadlines: serviceDeadline(func(ctx context.Context, end time.Time) (context.Context, context.CancelFunc) {
			// The lease of the slot stands: only a look is cut short.
			if end.Equal(leaseEnd) {
				return context.WithCancel(ctx)
			}
			return e.within(ctx, end)
		}),
		Slot: slot,
	})
}

// call is the service as one caller asks it.
func (e *engine) call(caller capabilityport.HandoffCaller) *Service { return e.over(e.slot(caller)) }

// sending is the service of a slot that always may ask, whose changes ask caller
// where they are stored and sent.
func (e *engine) sending(caller capabilityport.HandoffCaller) *Service {
	parts := e.parts
	parts.Effects = substituted{parts.Effects, caller}
	over := *e
	over.parts = parts
	return over.call(handofffixture.Allowed)
}

// substituted puts its caller in the place of the party's.
type substituted struct {
	capabilityport.HandoffEffects
	caller capabilityport.HandoffCaller
}

func (a substituted) Follow(ctx context.Context, input capabilityport.FollowParams) (task.Receipt, error) {
	by, effect := input.Party, input.Effect

	by.Caller = a.caller
	return a.HandoffEffects.Follow(ctx, capabilityport.FollowParams{
		Party:  by,
		Effect: effect,
	})
}

func (a substituted) Stop(ctx context.Context, input capabilityport.StopParams) (capabilityport.HandoffStopped, error) {
	by, effect := input.Party, input.Effect

	by.Caller = a.caller
	return a.HandoffEffects.Stop(ctx, capabilityport.StopParams{
		Party:  by,
		Effect: effect,
	})
}

func creating(operation string) CreateHandoffCommand {
	return CreateHandoffCommand{
		OperationID:      operation,
		DeadlineMillis:   deadline(),
		ProjectID:        handofffixture.ProjectID(handofffixture.Grant().Selection.Binding()),
		ExpectedRevision: handofffixture.Head,
		Message:          "do the work",
	}
}
func (e *engine) connector(client task.Client) *Service {
	slot := e.slot(handofffixture.Allowed)
	slot.Client = client
	return e.over(slot)
}

func (e *engine) created(operation string) string {
	e.T.Helper()
	return e.started(task.ChatGPT, operation)
}

func (e *engine) started(client task.Client, operation string) string {
	e.T.Helper()
	before := e.Codex.Sent()
	out, err := e.connector(client).CreateHandoff(context.Background(), creating(operation))
	if err != nil || !out.Accepted || out.Receipt.State != task.Known || out.DispatchID != operation {
		e.T.Fatal("create", out, err)
	}
	if e.Codex.Sent() == before {
		return out.TaskID
	}
	if err := e.Codex.Report(operation, task.ExecutionEvent{
		EventID: "tool",
		Kind:    task.ToolStarted,
		ItemID:  "item",
	}); err != nil {
		e.T.Fatal("the running turn lost its connection", err)
	}
	return out.TaskID
}
func (e *engine) status(taskID string) *ReadHandoffStatusResult {
	e.T.Helper()
	out, err := e.call(handofffixture.Allowed).ReadHandoffStatus(context.Background(), ReadHandoffStatusCommand{TaskID: taskID})
	if err != nil {
		e.T.Fatal("status", err)
	}
	return out
}
func (e *engine) rows() []Row {
	e.T.Helper()
	out, err := e.call(handofffixture.Allowed).ListHandoffs(context.Background(), ListHandoffsQuery{})
	if err != nil {
		e.T.Fatal("list", err)
	}
	return out.Rows
}

func following(taskID, dispatchID, operation string) SendMessageCommand {
	return SendMessageCommand{
		OperationID:    operation,
		DeadlineMillis: deadline(),
		TaskID:         taskID,
		DispatchID:     dispatchID,
		Message:        "and this",
	}
}

// owner is the service of the owner over the same run.
func (e *engine) owner(ways capabilityport.HandoffOwners) *ownersvc.Service {
	return ownersvc.New(ownersvc.Deps{
		Run:    &handofffixture.Run{Parts: &e.parts},
		Ways:   ways,
		Budget: handofffixture.Deadlines(),
		Clock:  e,
	})
}

func pressing(taskID, operation string) ownersvc.StopHandoffCommand {
	return ownersvc.StopHandoffCommand{
		OperationID:    operation,
		DeadlineMillis: deadline(),
		TaskID:         taskID,
		DispatchID:     "op",
	}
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
	capabilityport.HandoffAccess
	capabilityport.HandoffEffects
	during  func(capabilityport.HandoffCaller)
	err     error
	called  int
	message string
	// project is asked with the folder right that a create came with.
	project func(capabilityport.ProjectAccess)
}

func (r *recorded) ask(caller capabilityport.HandoffCaller) error {
	r.called++
	if r.during != nil {
		r.during(caller)
	}
	return r.err
}

// Offers is what a catalogue asks of each listed project.
func (r *recorded) Offers(_ context.Context, input capabilityport.OffersParams) (bool, error) {
	by := input.Party

	err := r.ask(by.Caller)
	return err == nil, err
}

func (r *recorded) Create(_ context.Context, input capabilityport.CreateParams) (*capabilityport.CreateResult, error) {
	by, c := input.Party, input.Creation

	r.message = strings.Join([]string{"create", c.OperationID, c.ProjectID, c.Revision, c.Message}, " ")
	if r.project != nil {
		r.project(by.Project)
	}
	return &capabilityport.CreateResult{
		TaskID:  named,
		Receipt: task.Receipt{},
	}, r.ask(by.Caller)
}

func (r *recorded) Follow(_ context.Context, input capabilityport.FollowParams) (task.Receipt, error) {
	by, c := input.Party, input.Effect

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

func (r *recorded) Stop(_ context.Context, input capabilityport.StopParams) (capabilityport.HandoffStopped, error) {
	by, c := input.Party, input.Effect

	r.message = strings.Join([]string{"stop", c.OperationID, c.TaskID, c.DispatchID}, " ")
	return capabilityport.HandoffStopped{}, r.ask(by.Caller)
}

// waiting is a change and a status that wait for a Codex that does not answer.
type waiting struct {
	capabilityport.HandoffAccess
	capabilityport.HandoffEffects
	began chan struct{}
}

func (w waiting) Create(ctx context.Context, _ capabilityport.CreateParams) (*capabilityport.CreateResult, error) {
	window := handofffixture.Deadlines().Execution(ctx)
	execution, cancel := window.Context, window.Cancel
	defer cancel()
	close(w.began)
	<-execution.Done()
	if ctx.Err() != nil {
		return &capabilityport.CreateResult{
			TaskID:  "",
			Receipt: task.Receipt{},
		}, domain.ErrUnavailable // Nothing could be settled any more.
	}
	return &capabilityport.CreateResult{
		TaskID:  named,
		Receipt: task.Receipt{State: task.Uncertain},
	}, nil
}

// Follow is one whose intent was not stored yet.
func (w waiting) Follow(ctx context.Context, _ capabilityport.FollowParams) (task.Receipt, error) {
	window := handofffixture.Deadlines().Execution(ctx)
	execution, cancel := window.Context, window.Cancel
	defer cancel()
	close(w.began)
	<-execution.Done()
	return task.Receipt{}, domain.ErrUnavailable
}

func (w waiting) Reading(ctx context.Context, _ capabilityport.ReadingParams) (*capabilityport.HandoffGrant, error) {
	close(w.began)
	<-ctx.Done()
	return nil, domain.ErrUnavailable
}

// granting is the saved route of a test, under the sandbox it names.
type granting struct {
	route   capabilityport.HandoffGrants
	sandbox string
	err     error
	asked   int
}

func (g *granting) Current(ctx context.Context) (*capabilityport.HandoffGrant, error) {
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
	refused   atomic.Bool
	withdrawn atomic.Bool
	expired   atomic.Bool
	stopped   atomic.Bool
	kinds     []string
	// asked runs while the lease is asked whether it still stands.
	asked func()
}

func (s *slotted) lease(kind string) func(context.Context) (*capabilityport.HandoffLease, error) {
	return func(context.Context) (*capabilityport.HandoffLease, error) {
		s.kinds = append(s.kinds, kind)
		if s.refused.Load() {
			return nil, domain.ErrState
		}
		current := func(context.Context) error {
			if s.asked != nil {
				s.asked()
			}
			if s.expired.Load() {
				return domain.ErrState
			}
			return nil
		}
		return &capabilityport.HandoffLease{
			Deadline: time.Now().Add(20 * time.Second),
			Current:  current,
		}, nil
	}
}

func (s *slotted) slot() capabilityport.HandoffSlot {
	return capabilityport.HandoffSlot{
		Client: task.ChatGPT,
		Access: &lent{
			admit: func(context.Context, publication.AgentProject) (bool, error) { return true, nil },
			read:  s.lease("read"),
			write: s.lease("write"),
			published: func(context.Context) error {
				if s.withdrawn.Load() {
					return domain.ErrState
				}
				return nil
			},
			stopped: func(context.Context) func(context.Context) bool {
				return func(context.Context) bool { return s.stopped.Load() }
			},
		},
	}
}

// serving is a service over a scripted run, whose parts are the fixture's.
type serving struct {
	e       *handofffixture.Engine
	ran     *handofffixture.Run
	ops     *recorded
	grants  *granting
	slotted *slotted
	d       Deps
}

func served(t *testing.T, rights task.HandoffRights) *serving {
	t.Helper()
	e := handofffixture.Start(t)
	s := &serving{
		e: e,
		ops: &recorded{
			HandoffAccess:  e.Access,
			HandoffEffects: e.Effects,
		},
		grants: &granting{
			route:   e.Saved,
			sandbox: "workspace-write",
		},
		slotted: &slotted{},
	}
	s.ran = &handofffixture.Run{Parts: &capabilityport.HandoffParts{
		Origin:      e.Grant.Origin,
		Journal:     e.Records,
		Lifetime:    e.Served,
		Access:      s.ops,
		Observation: e.Observation,
		Projects:    e.Agency,
		Effects:     s.ops,
	}}
	s.d = Deps{
		Rights:    rights,
		Run:       s.ran,
		Grants:    s.grants,
		Budget:    handofffixture.Deadlines(),
		Revisions: e,
		Clock:     e,
		// The pause is that of no reader here.
		Deadlines: serviceDeadline(e.Compressed(10 * time.Second)),
	}
	return s
}

func (s *serving) over(slot capabilityport.HandoffSlot) *Service {
	d := s.d
	d.Slot = slot
	return New(d)
}

func (s *serving) connector() *Service { return s.over(s.slotted.slot()) }

func (s *serving) create() error {
	_, err := s.connector().CreateHandoff(context.Background(), CreateHandoffCommand{
		OperationID:      "operation",
		DeadlineMillis:   deadline(),
		ProjectID:        handofffixture.ProjectID(handofffixture.Grant().Selection.Binding()),
		ExpectedRevision: handofffixture.Head,
		Message:          "do the work",
	})
	return err
}

func (s *serving) catalogue() error {
	_, err := s.connector().ReadCatalogue(context.Background())
	return err
}

// changes make each change of a task with what names it.
var changes = map[string]func(context.Context, *Service) (any, error){
	"create": func(ctx context.Context, c *Service) (any, error) {
		return c.CreateHandoff(ctx, CreateHandoffCommand{
			OperationID:      "operation",
			DeadlineMillis:   deadline(),
			ProjectID:        handofffixture.ProjectID(handofffixture.Grant().Selection.Binding()),
			ExpectedRevision: handofffixture.Head,
			Message:          "do the work",
		})
	},
	"message": func(ctx context.Context, c *Service) (any, error) {
		return c.SendMessage(ctx, SendMessageCommand{
			OperationID:    "operation",
			DeadlineMillis: deadline(),
			TaskID:         named,
			DispatchID:     "dispatch",
			Message:        "go on",
		})
	},
	"continue": func(ctx context.Context, c *Service) (any, error) {
		return c.ContinueHandoff(ctx, ContinueHandoffCommand{
			OperationID:    "operation",
			DeadlineMillis: deadline(),
			TaskID:         named,
			DispatchID:     "dispatch",
			Message:        "go on",
		})
	},
	"stop": func(ctx context.Context, c *Service) (any, error) {
		return c.StopHandoff(ctx, StopHandoffCommand{
			OperationID:    "operation",
			DeadlineMillis: deadline(),
			TaskID:         named,
			DispatchID:     "dispatch",
		})
	},
}

func TestANilServiceHasNoRights(t *testing.T) {
	if rights := Rights(nil); rights != (task.HandoffRights{}) {
		t.Fatal(rights)
	}
	want := task.HandoffRights{
		See:    true,
		Create: true,
	}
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
	for name, missing := range map[string]func(*Deps){
		"sight":          func(d *Deps) { d.Rights.See = false },
		"run":            func(d *Deps) { d.Run = nil },
		"grants":         func(d *Deps) { d.Grants = nil },
		"budget":         func(d *Deps) { d.Budget = nil },
		"revisions":      func(d *Deps) { d.Revisions = nil },
		"clock":          func(d *Deps) { d.Clock = nil },
		"deadline":       func(d *Deps) { d.Deadlines = nil },
		"missing client": func(d *Deps) { d.Slot.Client = "" },
		"unknown client": func(d *Deps) { d.Slot.Client = "unknown" },
		"slot":           func(d *Deps) { d.Slot = capabilityport.HandoffSlot{} },
	} {
		d := whole
		missing(&d)
		if New(d) != nil {
			t.Fatal("composed without", name)
		}
	}
}

func TestNothingIsServedWithoutTheRightToSee(t *testing.T) {
	for name, rights := range map[string]task.HandoffRights{
		"off":           {},
		"control alone": {Control: true},
	} {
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
			s := served(t, task.HandoffRights{
				See:     true,
				Control: true,
			})
			inside, resume := make(chan struct{}), make(chan struct{})
			release := sync.OnceFunc(func() { close(resume) })
			t.Cleanup(release)
			var before, after error
			s.ops.during = func(caller capabilityport.HandoffCaller) {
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
				want = domain.ErrUnavailable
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
				s := served(t, task.HandoffRights{
					See:     true,
					Control: true,
				})
				var last error
				s.ops.during = func(caller capabilityport.HandoffCaller) {
					s.slotted.asked = sync.OnceFunc(func() { begin(s) })
					last = caller(context.Background())
				}
				_, _ = change(context.Background(), s.connector())
				var want error
				if name != "stop" || ending == "connector" {
					want = domain.ErrUnavailable
				}
				if last != want {
					t.Fatal(last)
				}
			})
		}
	}
}

func TestSightGivesOnlyReadsAndControlAddsTheChanges(t *testing.T) {
	seen, controlled := served(t, task.HandoffRights{See: true}), served(t, task.HandoffRights{
		See:     true,
		Control: true,
	})
	if r := Rights(seen.connector()); !r.See || r.Controls() {
		t.Fatal("sight", r)
	}
	if r := Rights(controlled.connector()); !r.See || !r.Controls() {
		t.Fatal("control", r)
	}
	if seen.ran.Asked != 0 || controlled.ran.Asked != 0 || len(seen.slotted.kinds) != 0 {
		t.Fatal("composing a slot opened the lifetime or took a lease")
	}
	for name, without := range map[string]func(*capabilityport.HandoffSlot){
		"client": func(s *capabilityport.HandoffSlot) { s.Client = "" },
		"access": func(s *capabilityport.HandoffSlot) { s.Access = nil },
	} {
		slot := controlled.slotted.slot()
		without(&slot)
		if Rights(controlled.over(slot)).See {
			t.Fatal("served without", name)
		}
	}
}

func TestEveryReadReachesItsOperation(t *testing.T) {
	s := served(t, task.HandoffRights{
		See:    true,
		Create: true,
	})
	id := s.e.Created("op")
	c, ctx := s.connector(), context.Background()
	if out, err := c.ReadCatalogue(ctx); err != nil || len(out.Projects) != 1 || s.ops.called != 1 {
		t.Fatal(out, err)
	}
	if out, err := c.ListHandoffs(ctx, ListHandoffsQuery{
		Limit:  5,
		Cursor: "after",
	}); err != nil || len(out.Rows) != 1 || out.Rows[0].TaskID != id {
		t.Fatal(out, err)
	}
	s.ops.HandoffAccess = s.e.Access
	for _, asked := range []bool{true, false} {
		if out, err := c.ReadHandoffStatus(ctx, ReadHandoffStatusCommand{
			TaskID:          id,
			IncludeEvidence: asked,
		}); err != nil || out.Row.TaskID != id || (out.EvidenceState != "") != asked {
			t.Fatal(out, err)
		}
	}
	if out, err := c.ReadHandoffResult(ctx, ReadHandoffResultCommand{
		TaskID:     id,
		DispatchID: "op",
	}); err != nil || out.TaskID != id || out.DispatchID != "op" {
		t.Fatal(out, err)
	}
	if out, err := c.ReadOperation(ctx, ReadOperationQuery{OperationID: "op"}); err != nil || out.OperationID != "op" {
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
		s := served(t, task.HandoffRights{
			See:     true,
			Control: true,
		})
		if _, err := changes[name](context.Background(), s.connector()); err != nil || s.ops.message != told {
			t.Fatal(name, err, s.ops.message)
		}
	}
}

func TestAChangeOutOfTimeReachesNothing(t *testing.T) {
	s := served(t, task.HandoffRights{
		See:     true,
		Control: true,
	})
	for name, millis := range map[string]string{
		"passed":  "1",
		"too far": "99999999999999",
		"nothing": "",
	} {
		if out, err := s.connector().CreateHandoff(context.Background(), CreateHandoffCommand{
			OperationID:    "operation",
			DeadlineMillis: millis,
		}); out != nil || !errors.Is(err, domain.ErrInvalid) {
			t.Fatal(name, out, err)
		}
	}
	// One whose call had ended is not a request that does not read.
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := changes["create"](ended, s.connector()); err != domain.ErrUnavailable {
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
		s := served(t, task.HandoffRights{
			See:     true,
			Control: true,
		})
		withdraw(s.slotted)
		if read, change := s.catalogue(), s.create(); read != domain.ErrUnavailable || change != domain.ErrUnavailable {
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
	s := served(t, task.HandoffRights{
		See:     true,
		Control: true,
	})
	s.slotted.withdrawn.Store(true)
	if err := s.create(); err != domain.ErrUnavailable {
		t.Fatal(err)
	}
	if s.grants.asked != 0 || len(s.slotted.kinds) != 0 || s.ran.Asked != 0 {
		t.Fatal("a withdrawn publication was followed by", s.grants.asked, s.slotted.kinds, s.ran.Asked)
	}
}

func TestWithdrawalDuringACallWithholdsTheAnswer(t *testing.T) {
	for name, c := range map[string]struct {
		err    error
		want   error
		effect bool
	}{
		"a read":              {nil, domain.ErrUnavailable, false},
		"a refused read":      {domain.ErrNotFound, domain.ErrUnavailable, false},
		"a read gone unknown": {domain.ErrUnknown, domain.ErrUnknown, false},
		"a stored create":     {nil, domain.ErrUnknown, true},
		"an unknown create":   {domain.ErrUnknown, domain.ErrUnknown, true},
		// A repeat of a stored create can be answered with a refusal.
		"a refused create":       {domain.ErrIdentity, domain.ErrUnknown, true},
		"a create held by other": {capabilityport.ErrHandoffHeld, capabilityport.ErrHandoffHeld, true},
	} {
		for how, withdraw := range map[string]func(*slotted){
			"lease":       func(s *slotted) { s.expired.Store(true) },
			"publication": func(s *slotted) { s.withdrawn.Store(true) },
		} {
			s := served(t, task.HandoffRights{
				See:     true,
				Control: true,
			})
			s.ops.err = c.err
			s.ops.during = func(caller capabilityport.HandoffCaller) {
				if err := caller(context.Background()); err != nil {
					t.Fatal(name, how, "refused before the change", err)
				}
				withdraw(s.slotted)
				if err := caller(context.Background()); err != domain.ErrUnavailable {
					t.Fatal(name, how, "the service was not told", err)
				}
			}
			var out any
			var err error
			if c.effect {
				made, failed := s.connector().CreateHandoff(context.Background(), CreateHandoffCommand{
					OperationID:    "operation",
					DeadlineMillis: deadline(),
				})
				out, err = made == nil, failed
			} else {
				found, failed := s.connector().ReadCatalogue(context.Background())
				out, err = found == nil, failed
			}
			if err != c.want || out != true {
				t.Fatal(name, how, err)
			}
		}
	}
}

// Every change takes the write lease, whatever the saved route may do.
func TestEveryChangeTakesAWriteLease(t *testing.T) {
	for name, saved := range map[string]granting{
		"writes":    {sandbox: "workspace-write"},
		"reads":     {sandbox: "read-only"},
		"not known": {err: errors.New("unread")},
	} {
		s := served(t, task.HandoffRights{
			See:     true,
			Control: true,
		})
		s.grants.sandbox, s.grants.err = saved.sandbox, saved.err
		_, followed := changes["message"](context.Background(), s.connector())
		if change, read := s.create(), s.catalogue(); followed != nil || change != nil || read != nil || !slices.Equal(s.slotted.kinds, []string{"write", "write", "read"}) {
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
		}, domain.ErrUnavailable},
		"status": {func(ctx context.Context, c *Service, id string) (any, error) {
			return c.ReadHandoffStatus(ctx, ReadHandoffStatusCommand{TaskID: id})
		}, domain.ErrUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			s := served(t, task.HandoffRights{
				See:     true,
				Control: true,
			})
			id := s.e.Created("op")
			held := waiting{s.e.Access, s.e.Effects, make(chan struct{})}
			s.ran.Parts.Access, s.ran.Parts.Effects = held, held
			over, answered := make(chan struct{}), make(chan error, 1)
			go func() {
				out, err := c.call(budgetcap.Ending(context.Background(), over), s.connector(), id)
				if made, ok := out.(*CreateHandoffResult); err == nil && (!ok || made.Receipt.State != task.Uncertain) {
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
	s := served(t, task.HandoffRights{
		See:    true,
		Create: true,
	})
	c := s.connector()
	if r := Rights(c); !r.Creates() || r.Controls() || s.create() != nil {
		t.Fatal("start was not selected independently")
	}
	for _, name := range []string{"message", "continue", "stop"} {
		if _, err := changes[name](context.Background(), c); err != domain.ErrUnsupported {
			t.Fatal(name, err)
		}
	}
	if s.ops.called != 1 {
		t.Fatal(s.ops.called)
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
	slot.Access.(*lent).published = func(context.Context) error { asked++; return nil }
	call := e.over(slot)
	ctx, id := context.Background(), e.TaskID("op")
	for _, step := range []struct {
		name string
		want int
		ask  func() error
	}{
		{"create", 12, func() error { _, err := call.CreateHandoff(ctx, creating("op")); return err }},
		{"status", 5, func() error { _, err := call.ReadHandoffStatus(ctx, ReadHandoffStatusCommand{TaskID: id}); return err }},
		{"message", 11, func() error { _, err := call.SendMessage(ctx, following(id, "op", "steer")); return err }},
		{"continue", 11, func() error {
			e.Codex.End("op", task.Completed, "")
			_, err := call.ContinueHandoff(ctx, ContinueHandoffCommand(following(id, "op", "next")))
			return err
		}},
		{"stop", 13, func() error { _, err := call.StopHandoff(ctx, stopping(id, "next", "stop")); return err }},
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
		"catalogue": failed(call.ReadCatalogue(ctx)),
		"list":      failed(call.ListHandoffs(ctx, ListHandoffsQuery{})),
		"status":    failed(call.ReadHandoffStatus(ctx, ReadHandoffStatusCommand{TaskID: id})),
		"result": failed(call.ReadHandoffResult(ctx, ReadHandoffResultCommand{
			TaskID:     id,
			DispatchID: "op",
		})),
		"operation": failed(call.ReadOperation(ctx, ReadOperationQuery{OperationID: "op"})),
		"create":    failed(call.CreateHandoff(ctx, creating("next"))),
		"message":   failed(call.SendMessage(ctx, following(id, "op", "steer"))),
		"continue":  failed(call.ContinueHandoff(ctx, ContinueHandoffCommand(following(id, "op", "next")))),
		"stop":      failed(call.StopHandoff(ctx, stopping(id, "op", "stop"))),
	} {
		if err != domain.ErrUnavailable {
			t.Error(name, err)
		}
	}
	if e.Reads != 0 || e.Codex.Sent() != 1 || !bytes.Equal(stored, e.Bytes()) {
		t.Fatal("something was read, stored or sent", e.Reads)
	}
}

func TestForServesTheSlotAndKeepsTheRest(t *testing.T) {
	composed := Deps{Rights: task.HandoffRights{See: true}}
	served := composed.For(capabilityport.HandoffSlot{
		Client: task.ChatGPT,
		Access: &lent{},
	})
	if served.Slot.Access == nil || served.Rights != composed.Rights || composed.Slot.Access != nil {
		t.Fatal("slot of the handoff", served.Rights)
	}
}

func TestSlotsConcealForeignIDsLikeMissingIDs(t *testing.T) {
	ctx := t.Context()
	for _, pair := range [][2]task.Client{{task.ChatGPT, task.ClaudeLocal}, {task.ClaudeLocal, task.ChatGPT}} {
		t.Run(string(pair[0]), func(t *testing.T) {
			e := start(t)
			id := e.started(pair[0], "op")
			other := e.connector(pair[1])
			before := e.Bytes()
			for name, ask := range map[string]func(string, string) (any, error){
				"status": func(key, _ string) (any, error) {
					return other.ReadHandoffStatus(ctx, ReadHandoffStatusCommand{
						TaskID:          key,
						IncludeEvidence: true,
					})
				},
				"result": func(key, op string) (any, error) {
					return other.ReadHandoffResult(ctx, ReadHandoffResultCommand{
						TaskID:     key,
						DispatchID: op,
					})
				},
				"operation": func(_, op string) (any, error) {
					return other.ReadOperation(ctx, ReadOperationQuery{OperationID: op})
				},
				"message": func(key, op string) (any, error) {
					return other.SendMessage(ctx, following(key, op, "message"))
				},
				"continue": func(key, op string) (any, error) {
					return other.ContinueHandoff(ctx, ContinueHandoffCommand(following(key, op, "next")))
				},
				"stop": func(key, op string) (any, error) {
					return other.StopHandoff(ctx, stopping(key, op, "stop"))
				},
			} {
				t.Run(name, func(t *testing.T) {
					missing, absent := ask(named, "absent")
					got, err := ask(id, "op")
					if absent != domain.ErrNotFound || err != absent || !reflect.DeepEqual(got, missing) || !reflect.ValueOf(got).IsNil() {
						t.Fatalf("foreign (%v, %v), missing (%v, %v)", got, err, missing, absent)
					}
				})
			}
			if page, err := other.ListHandoffs(ctx, ListHandoffsQuery{}); err != nil || len(page.Rows) != 0 || page.Next != "" {
				t.Fatal("foreign list", page, err)
			}
			if got, err := other.CreateHandoff(ctx, creating("op")); err != domain.ErrUnknown || got != nil {
				t.Fatal("foreign replay", got, err)
			}
			if got, err := other.CreateHandoff(ctx, creating("another")); err != domain.ErrBusy || got != nil {
				t.Fatal("shared folder", got, err)
			}
			if got, err := other.StopHandoff(ctx, stopping(id, "op", "op")); err != domain.ErrUnknown || got != nil {
				t.Fatal("foreign operation reused for a stop", got, err)
			}
			if !bytes.Equal(before, e.Bytes()) || e.Codex.Sent() != 1 {
				t.Fatal("foreign call changed the journal or sent work")
			}
		})
	}
}

func TestEachSlotKeepsItsOwnTasksAndOperationsAfterRestart(t *testing.T) {
	ctx := t.Context()
	e := start(t)
	first := e.created("first")
	e.Codex.End("first", task.Completed, "one")
	e.status(first)
	second := e.started(task.ClaudeLocal, "second")
	e.Codex.End("second", task.Completed, "two")
	e = e.restart()
	if _, err := e.Observation.Sweep(ctx, capabilityport.SweepParams{
		After: "",
		Kept:  nil,
	}); err != nil {
		t.Fatal(err)
	}
	if recovered, err := e.Store.FindTask(ctx, second); err != nil || recovered.Task.Lifecycle() != task.Completed || !task.ClaudeLocal.Owns(recovered.Task.Admission().Binding) {
		t.Fatal("collection lost the stored client", recovered, err)
	}
	for _, example := range []struct {
		client    task.Client
		id        string
		operation string
		answer    string
		foreign   string
	}{{task.ChatGPT, first, "first", "one", "second"}, {task.ClaudeLocal, second, "second", "two", "first"}} {
		call := e.connector(example.client)
		page, err := call.ListHandoffs(ctx, ListHandoffsQuery{})
		if err != nil || len(page.Rows) != 1 || page.Rows[0].TaskID != example.id || page.Next != "" {
			t.Fatal(example.client, page, err)
		}
		if got, err := call.ReadHandoffStatus(ctx, ReadHandoffStatusCommand{TaskID: example.id}); err != nil || got.Row.Lifecycle != task.Completed {
			t.Fatal(example.client, got, err)
		}
		if got, err := call.ReadHandoffResult(ctx, ReadHandoffResultCommand{
			TaskID:     example.id,
			DispatchID: example.operation,
		}); err != nil || got.Text != example.answer {
			t.Fatal(example.client, got, err)
		}
		if got, err := call.ReadOperation(ctx, ReadOperationQuery{OperationID: example.operation}); err != nil || got.TaskID != example.id {
			t.Fatal(example.client, got, err)
		}
		if got, err := call.ReadHandoffResult(ctx, ReadHandoffResultCommand{
			TaskID:     example.id,
			DispatchID: example.foreign,
		}); err != domain.ErrNotFound || got != nil {
			t.Fatal("foreign dispatch", got, err)
		}
	}
	claude := e.connector(task.ClaudeLocal)
	if _, err := claude.ContinueHandoff(ctx, ContinueHandoffCommand(following(second, "second", "another"))); err != nil {
		t.Fatal(err)
	}
	if _, err := claude.SendMessage(ctx, following(second, "another", "message")); err != nil {
		t.Fatal(err)
	}
	if _, err := claude.StopHandoff(ctx, stopping(second, "another", "interrupt")); err != nil {
		t.Fatal(err)
	}
	if got, err := e.connector(task.ChatGPT).ReadOperation(ctx, ReadOperationQuery{OperationID: "interrupt"}); err != domain.ErrNotFound || got != nil {
		t.Fatal("foreign stop", got, err)
	}
}

type serviceDeadline func(context.Context, time.Time) (context.Context, context.CancelFunc)

func (f serviceDeadline) WithDeadline(ctx context.Context, end time.Time) (context.Context, context.CancelFunc) {
	return f(ctx, end)
}

func (serviceDeadline) WithTimeout(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, limit)
}
