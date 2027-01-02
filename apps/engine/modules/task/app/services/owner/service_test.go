package owner

import (
	"context"
	"errors"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	handoffcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/handoff"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/tests/support/handofffixture"
)

// engine is one run of the fixture with the ports the service is composed over.
type engine struct {
	*handofffixture.Engine
	parts capabilityport.HandoffParts
}

// composed takes the ports of a run of the fixture.
func composed(run *handofffixture.Engine) *engine {
	run.T.Helper()
	return &engine{Engine: run,
		parts: capabilityport.HandoffParts{
			Origin:      run.Grant.Origin,
			Journal:     run.Records,
			Lifetime:    run.Served,
			Access:      run.Access,
			Observation: run.Observation,
			Projects:    run.Agency,
			Effects:     run.Effects,
		}}
}

func start(t *testing.T) *engine   { t.Helper(); return composed(handofffixture.Start(t)) }
func (e *engine) restart() *engine { e.T.Helper(); return composed(e.Engine.Restart()) }

// serving is the service of the owner over the given ports.
func serving(e *engine, parts *capabilityport.HandoffParts, ways capabilityport.HandoffOwners) *Service {
	return New(Deps{
		Run:    &handofffixture.Run{Parts: parts},
		Ways:   ways,
		Budget: handofffixture.Deadlines(),
		Clock:  e,
	})
}

func (e *engine) owner(ways capabilityport.HandoffOwners) *Service { return serving(e, &e.parts, ways) }

// switchedOff takes everything from the connector: no right and no route.
func (e *engine) switchedOff() *engine { e.SwitchedOff(); return e }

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

// connector is the connector's service of the same run, over a slot that may ask
// everything: it makes the tasks an owner is told of.
func (e *engine) connector() *handoffsvc.Service {
	return e.slotFor(task.ChatGPT)
}

func (e *engine) slotFor(client task.Client) *handoffsvc.Service {
	end := time.Now().Add(time.Hour)
	lease := func(context.Context) (*capabilityport.HandoffLease, error) {
		return &capabilityport.HandoffLease{
			Deadline: end,
			Current:  handofffixture.Allowed,
		}, nil
	}
	return handoffsvc.New(handoffsvc.Deps{
		Rights: task.HandoffRights{
			See:     true,
			Create:  true,
			Control: true,
		},
		Run:       &handofffixture.Run{Parts: &e.parts},
		Grants:    e.Saved,
		Budget:    handofffixture.Deadlines(),
		Revisions: e,
		Clock:     e,
		// The engine's clock stands still, so a look ends after its share of it.
		Deadlines: serviceDeadline(func(ctx context.Context, until time.Time) (context.Context, context.CancelFunc) {
			if until.Equal(end) {
				return context.WithCancel(ctx)
			}
			return e.Within(ctx, until)
		}),
		Slot: capabilityport.HandoffSlot{
			Client: client,
			Access: &lent{
				admit: func(ctx context.Context, project publication.AgentProject) (bool, error) {
					return e.Project(ctx, project)
				},
				read:      lease,
				write:     lease,
				published: handofffixture.Allowed,
				stopped: func(context.Context) func(context.Context) bool {
					return func(context.Context) bool { return false }
				},
			},
		},
	})
}

func creating(operation string) handoffsvc.CreateHandoffCommand {
	return handoffsvc.CreateHandoffCommand{
		OperationID:      operation,
		DeadlineMillis:   deadline(),
		ProjectID:        handofffixture.ProjectID(handofffixture.Grant().Selection.Binding()),
		ExpectedRevision: handofffixture.Head,
		Message:          "do the work",
	}
}

func (e *engine) created(operation string) string {
	e.T.Helper()
	before := e.Codex.Sent()
	out, err := e.connector().CreateHandoff(context.Background(), creating(operation))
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

func (e *engine) status(taskID string) *handoffsvc.ReadHandoffStatusResult {
	e.T.Helper()
	out, err := e.connector().ReadHandoffStatus(context.Background(), handoffsvc.ReadHandoffStatusCommand{TaskID: taskID})
	if err != nil {
		e.T.Fatal("status", err)
	}
	return out
}

func following(taskID, dispatchID, operation string) handoffsvc.SendMessageCommand {
	return handoffsvc.SendMessageCommand{
		OperationID:    operation,
		DeadlineMillis: deadline(),
		TaskID:         taskID,
		DispatchID:     dispatchID,
		Message:        "and this",
	}
}

func stopping(taskID, dispatchID, operation string) handoffsvc.StopHandoffCommand {
	return handoffsvc.StopHandoffCommand{
		OperationID:    operation,
		DeadlineMillis: deadline(),
		TaskID:         taskID,
		DispatchID:     dispatchID,
	}
}

// rowsOf is the rows of the owner's list.
func rowsOf(ctx context.Context, o *Service) ([]Row, error) {
	out, err := o.ListHandoffs(ctx)
	if out == nil {
		return nil, err
	}
	return out.Rows, err
}

func pressing(taskID, operation string) StopHandoffCommand {
	return StopHandoffCommand{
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

func press() StopHandoffCommand {
	return StopHandoffCommand{
		OperationID:    "press",
		TaskID:         named,
		DispatchID:     "dispatch",
		DeadlineMillis: deadline(),
	}
}

func TestNewNeedsEveryPort(t *testing.T) {
	e := start(t)
	whole := Deps{
		Run:    &handofffixture.Run{Parts: &e.parts},
		Ways:   &handofffixture.OwnerWay{E: e.Engine},
		Budget: handofffixture.Deadlines(),
		Clock:  e,
	}
	if New(whole) == nil {
		t.Fatal("not composed")
	}
	for name, without := range map[string]func(*Deps){
		"run":    func(d *Deps) { d.Run = nil },
		"ways":   func(d *Deps) { d.Ways = nil },
		"budget": func(d *Deps) { d.Budget = nil },
		"clock":  func(d *Deps) { d.Clock = nil },
	} {
		d := whole
		without(&d)
		if New(d) != nil {
			t.Fatal("composed without", name)
		}
	}
}

// The owner has their operations whatever the connector is granted.
func TestTheOwnerNeedsNoRight(t *testing.T) {
	for name, rights := range map[string]task.HandoffRights{
		"off": {},
		"see": {See: true},
		"control": {
			See:     true,
			Control: true,
		},
	} {
		s := ownedOver(t, rights, &handofffixture.OwnerWay{})
		if rows, err := rowsOf(context.Background(), s.Service); err != nil || len(rows) != 0 {
			t.Fatal(name, rows, err)
		}
	}
	// Without the owner nothing changes.
	if ownedOver(t, task.HandoffRights{}, nil).Service != nil {
		t.Fatal("the owner's operations without an owner")
	}
}

// told is the journal and the effects of the parts, with what a test put there.
type told struct {
	capabilityport.ProfileJournal
	capabilityport.HandoffEffects
	rows    []repoport.ProfileTask
	stopped capabilityport.HandoffStopped
	err     error
	stops   []capabilityport.HandoffEffect
	// bounded says whether a stop came with a deadline.
	bounded bool
}

func (o *told) List(context.Context) ([]repoport.ProfileTask, error) { return o.rows, o.err }

func (o *told) FindTask(context.Context, string) (*repoport.Snapshot, error) {
	return &repoport.Snapshot{Task: o.rows[0].Snapshot.Task}, nil
}

func (o *told) FindOperation(context.Context, string) (*repoport.OperationRecord, error) {
	return nil, nil
}

func (o *told) Stop(ctx context.Context, input capabilityport.StopParams) (capabilityport.HandoffStopped, error) {
	c := input.Effect

	o.stops = append(o.stops, c)
	_, o.bounded = ctx.Deadline()
	return o.stopped, o.err
}

func TestAnOwnersCallIsBoundedAndTellsWhatItsOperationDid(t *testing.T) {
	e := start(t)
	found := repoport.ProfileTask{Snapshot: repoport.Snapshot{Task: restored(t, task.Stored{
		Admission: owners(named),
		ID:        named,
		Binding:   e.Grant.Selection.Binding(),
		Run:       task.Run{Lifecycle: task.Unknown},
	})}}
	op := &told{
		rows:    []repoport.ProfileTask{found},
		stopped: capabilityport.HandoffStopped{Receipt: task.Receipt{State: task.Uncertain}},
	}
	parts := e.parts
	parts.Journal, parts.Effects = op, op
	s := serving(e, &parts, &handofffixture.OwnerWay{E: e.Engine})
	if rows, err := rowsOf(context.Background(), s); err != nil || len(rows) != 1 || rows[0].Folder != found.Snapshot.Task.Binding().Writer.Path {
		t.Fatal(rows, err)
	}
	asked := press()
	out, err := s.StopHandoff(context.Background(), asked)
	want := StopHandoffResult{
		TaskID:    named,
		Requested: true,
		Receipt:   op.stopped.Receipt,
	}
	effect := capabilityport.HandoffEffect{
		Action:      task.Cancel,
		OperationID: asked.OperationID,
		TaskID:      asked.TaskID,
		DispatchID:  asked.DispatchID,
	}
	if err != nil || *out != want || !op.bounded || len(op.stops) != 1 || op.stops[0] != effect {
		t.Fatal(out, err, op.stops)
	}
	for _, want := range []error{domain.ErrUnavailable, domain.ErrNotFound, errors.Join(domain.ErrUnknown, domain.ErrNotFound)} {
		op.err = want
		if out, err := s.StopHandoff(context.Background(), press()); out != nil || err != want {
			t.Fatal(out, err)
		}
		// A journal that does not read says nothing of its own.
		if rows, err := rowsOf(context.Background(), s); rows != nil || err != domain.ErrUnknown {
			t.Fatal(rows, err)
		}
	}
}

func TestAnOwnersStopOutOfTimeOpensNothing(t *testing.T) {
	s := ownedOver(t, task.HandoffRights{}, &handofffixture.OwnerWay{})
	late := press()
	late.DeadlineMillis = "1"
	if out, err := s.StopHandoff(context.Background(), late); out != nil || !errors.Is(err, domain.ErrInvalid) || s.opens != 0 {
		t.Fatal(out, err, s.opens)
	}
	// Nothing was called, so the end of the run has no lifetime to end.
	if err := s.lifetime.Retire(context.Background()); err != nil || s.retired.Load() != 0 {
		t.Fatal(err, s.retired.Load())
	}
	if rows, err := rowsOf(context.Background(), s.Service); rows != nil || err != domain.ErrUnavailable || s.opens != 0 {
		t.Fatal("answered after the end", rows, err)
	}
}

func TestTheEndOfTheRunEndsWhatTheOwnerOpened(t *testing.T) {
	s := ownedOver(t, task.HandoffRights{}, &handofffixture.OwnerWay{})
	if _, err := rowsOf(context.Background(), s.Service); err != nil || s.opens != 1 {
		t.Fatal(err, s.opens)
	}
	if err := s.lifetime.Retire(context.Background()); err != nil || s.retired.Load() != 1 {
		t.Fatal(err, s.retired.Load())
	}
}

// An opening that was not plainly refused may hide what this call repeats.
func TestAnOwnersCallOverAnUnprovedOpeningIsUnknown(t *testing.T) {
	s := ownedOver(t, task.HandoffRights{}, &handofffixture.OwnerWay{})
	s.opening = errors.New("journal said nothing")
	if out, err := s.StopHandoff(context.Background(), press()); out != nil || err != domain.ErrUnknown {
		t.Fatal(out, err)
	}
}

// running is the owner's service over the real run, whose lifetime a test counts.
type running struct {
	*Service
	lifetime *handoffcap.Capability
	opens    int
	opening  error
	retired  atomic.Int32
}

func ownedOver(t *testing.T, rights task.HandoffRights, ways capabilityport.HandoffOwners) *running {
	t.Helper()
	e := handofffixture.Start(t)
	s := &running{}
	s.lifetime = handoffcap.New(handoffcap.Deps{
		Rights:    rights,
		Clock:     wall{},
		Deadlines: systemclock.System{},
		Open: serviceOpener(func(func()) (capabilityport.HandoffParts, error) {
			s.opens++
			if s.opening != nil {
				return capabilityport.HandoffParts{}, s.opening
			}
			return e.Ports(e.Saved, func() {}), nil
		}),
		Agents:    idle,
		Daemon:    idle,
		Discovery: idle,
		Lifetime: serviceRetirement(func(ctx context.Context, join func(context.Context) bool) error {
			s.retired.Add(1)
			join(ctx)
			return nil
		}),
	})
	s.Service = New(Deps{
		Run:    s.lifetime,
		Ways:   ways,
		Budget: handofffixture.Deadlines(),
		Clock:  wall{},
	})
	return s
}

// idleOwner is an owner that has nothing to end.
type idleOwner struct{}

func (idleOwner) Close(context.Context) error { return nil }

var idle idleOwner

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

// owners is a closed admission of the owner of these tests.
func owners(taskID string) task.ExecutionAdmission {
	return task.ExecutionAdmission{
		Binding: task.AdmissionBinding{
			OwnerID:       "owner",
			SessionID:     "session",
			TaskID:        taskID,
			TaskEpoch:     1,
			ParticipantID: "participant",
			TurnID:        "farol-turn",
		},
		State: task.AdmissionClosed,
	}
}

type serviceDeadline func(context.Context, time.Time) (context.Context, context.CancelFunc)

func (f serviceDeadline) WithDeadline(ctx context.Context, end time.Time) (context.Context, context.CancelFunc) {
	return f(ctx, end)
}

func (serviceDeadline) WithTimeout(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, limit)
}

type serviceOpener func(func()) (capabilityport.HandoffParts, error)

func (f serviceOpener) Open(launched func()) (capabilityport.HandoffParts, error) {
	return f(launched)
}

type serviceRetirement func(context.Context, func(context.Context) bool) error

func (f serviceRetirement) Retire(ctx context.Context, join func(context.Context) bool) error {
	return f(ctx, join)
}
