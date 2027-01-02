package turn

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	admissioncap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/admission"
	budgetcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	systemclock "github.com/legrch/farol/pkg/clock"
)

// These providers and atomic in-memory journals prove application policy only.
// They do not qualify durable filesystem publication, a native host or a provider.
// CPU policy fixtures: real turn and Owner over an atomic memory journal; no
// native persistence, CLI/provider operation or actual parent Chat qualification.

var ctx = context.Background()

type fakeJournal struct {
	repoport.AdmissionJournal // what no test here reaches
	mu                        sync.Mutex
	tasks                     map[string]repoport.Snapshot
	ops                       map[string]repoport.OperationRecord
	lineage                   map[string]task.Reference
	failAdmit                 bool
	failFinish                bool
	failObserve               bool
	failProgress              bool
}

func journal() *fakeJournal {
	return &fakeJournal{
		tasks:   map[string]repoport.Snapshot{},
		ops:     map[string]repoport.OperationRecord{},
		lineage: map[string]task.Reference{},
	}
}

func (j *fakeJournal) FindOperation(_ context.Context, id string) (*repoport.OperationRecord, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	op, ok := j.ops[id]
	if !ok {
		return nil, nil
	}
	return &op, nil
}

func (j *fakeJournal) FindTask(_ context.Context, id string) (*repoport.Snapshot, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	s, ok := j.tasks[id]
	if !ok {
		return nil, nil
	}
	return &s, nil
}

func (j *fakeJournal) AdmitTask(_ context.Context, p repoport.AdmitTaskParams) (*repoport.Admission, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if op, ok := j.ops[p.Intent.OperationID]; ok {
		return &repoport.Admission{
			Operation: op,
			Snapshot:  j.tasks[p.Intent.TaskID],
		}, nil
	}
	snapshot, exists := j.tasks[p.Intent.TaskID]
	if (p.Intent.Action == task.Create && exists) || (p.Intent.Action != task.Create && !exists) || snapshot.Revision != p.Revision {
		return nil, domain.ErrConflict
	}
	if snapshot.Pending != "" {
		return nil, domain.ErrUnknown
	}
	if !exists {
		snapshot.Task = p.Prepared
	}
	stored := task.Stored{
		Admission: p.Prepared.Admission(),
		ID:        snapshot.Task.ID(),
		Binding:   snapshot.Task.Binding(),
		Parent:    snapshot.Task.Parent(),
		Run:       snapshot.Task.Run(),
	}
	changed, err := task.Rehydrate(stored)
	if err != nil {
		return nil, err
	}
	snapshot.Task = changed
	snapshot.Pending = p.Intent.OperationID
	snapshot.Revision++
	op := repoport.OperationRecord{
		Intent:  p.Intent,
		Receipt: task.Receipt{State: task.Uncertain},
	}
	j.ops[p.Intent.OperationID] = op
	j.tasks[p.Intent.TaskID] = snapshot
	if j.failAdmit {
		return nil, errors.New("lost admit acknowledgement")
	}
	return &repoport.Admission{
		Operation: op,
		Snapshot:  snapshot,
		Claimed:   true,
	}, nil
}

func (j *fakeJournal) RecordProgress(_ context.Context, p repoport.RecordProgressParams) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	op := j.ops[p.OperationID]
	s := j.tasks[op.Intent.TaskID]
	if s.Pending != p.OperationID || !j.lineage[p.OperationID].Extend(p.Lineage, op.Intent.Binding.Provider) {
		return domain.ErrIdentity
	}
	j.lineage[p.OperationID] = p.Lineage
	op.Lineage = p.Lineage
	j.ops[p.OperationID] = op
	if j.failProgress {
		return errors.New("lost progress acknowledgement")
	}
	return nil
}

func (j *fakeJournal) FinishTask(_ context.Context, p repoport.FinishTaskParams) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	op := j.ops[p.OperationID]
	s := j.tasks[op.Intent.TaskID]
	if s.Pending != p.OperationID || op.Settled {
		return domain.ErrConflict
	}
	if p.Receipt.State == task.Known && op.Intent.Action != task.Deliver && !j.lineage[p.OperationID].Extend(p.Receipt.Reference, op.Intent.Binding.Provider) {
		return domain.ErrIdentity
	}
	op.Receipt = p.Receipt
	op.Settled = true
	s.Task = p.Task
	s.Pending = ""
	s.Revision++
	j.ops[p.OperationID] = op
	j.tasks[p.Task.ID()] = s
	if j.failFinish {
		return errors.New("lost finish acknowledgement")
	}
	return nil
}

func (j *fakeJournal) RecordObservation(_ context.Context, p repoport.RecordObservationParams) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	s := j.tasks[p.Task.ID()]
	if j.failObserve || s.Revision != p.Snapshot.Revision || s.Pending != "" || s.Task.Reference() != p.Task.Reference() {
		return domain.ErrConflict
	}
	s.Task = p.Task
	s.Revision++
	j.tasks[p.Task.ID()] = s
	if p.Task.Lifecycle().Terminal() {
		op := j.ops[p.Task.DispatchID()]
		op.Receipt.Lifecycle, op.Receipt.Result = p.Task.Lifecycle(), p.Task.Result()
		j.ops[p.Task.DispatchID()] = op
	}
	return nil
}

type fakeAuthority struct {
	mu      sync.Mutex
	binding task.Binding
	denied  bool
	checks  int
	denyAt  int
}

func binding(p task.Provider) task.Binding {
	return task.Binding{
		Provider:    p,
		ProfileID:   "dev",
		HostID:      "host-A",
		ProjectID:   "project",
		WorkspaceID: "writer",
		Project: task.Root{
			Path:               "/fixture/project",
			Device:             "1",
			Inode:              "2",
			GitCommonDirectory: "/fixture/project/.git",
		},
		Writer: task.Root{
			Path:               "/fixture/writer",
			Device:             "1",
			Inode:              "3",
			GitCommonDirectory: "/fixture/project/.git",
		},
		ModelAlias:   "selected",
		Model:        "installed-model",
		Effort:       "high",
		ConfigDigest: "config-A",
	}
}

func (a *fakeAuthority) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return a.binding, nil
}

func (a *fakeAuthority) Recheck(context.Context, task.Binding) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.checks++
	if a.denied || (a.denyAt > 0 && a.checks >= a.denyAt) {
		return domain.ErrState
	}
	return nil
}

type fakeProvider struct {
	calls               int
	reads               int
	caps                task.Capabilities
	receipt             task.Receipt
	dispatchErr         error
	observation         clientport.Observation
	progress            []task.Reference
	ignoreProgressError bool
	dispatch            func(func(task.Reference) error)
}

func (p *fakeProvider) Supports(context.Context, task.Binding) (task.Capabilities, error) {
	return p.caps, nil
}

func (p *fakeProvider) DispatchObserved(_ context.Context, input clientport.DispatchObservedParams) (task.Receipt, error) {
	progress := input.Progress

	p.calls++
	if p.dispatch != nil {
		p.dispatch(progress)
	}
	for _, r := range p.progress {
		if err := progress(r); err != nil && !p.ignoreProgressError {
			return task.Receipt{}, err
		}
	}
	return p.receipt, p.dispatchErr
}

func (p *fakeProvider) Observe(context.Context, clientport.ObserveParams) (clientport.Observation, error) {
	p.reads++
	return p.observation, nil
}

func setup(p task.Provider) (driven, *fakeJournal, *fakeAuthority, *fakeProvider) {
	ref := reference(p, "turn-1")
	vendor := &fakeProvider{
		caps: task.Capabilities{
			Create:   true,
			Continue: p == task.Codex,
			Resume:   p == task.Claude,
			Message:  p == task.Codex,
			Cancel:   p == task.Codex,
		},
		receipt: task.Receipt{
			State:     task.Known,
			Reference: ref,
			Lifecycle: task.Running,
		},
		observation: clientport.Observation{
			Reference: ref,
			Lifecycle: task.Completed,
			Result:    "final",
		},
	}
	j := journal()
	a := &fakeAuthority{binding: binding(p)}
	return newService(j, a, vendor), j, a, vendor
}

func reference(p task.Provider, turn string) task.Reference {
	if p == task.Codex {
		return task.Reference{
			ThreadID: "thread",
			TurnID:   turn,
		}
	}
	invocation := turn
	if turn == "turn-1" {
		invocation = "create-1"
	}
	if turn == "turn-2" {
		invocation = "follow-up"
	}
	return task.Reference{
		SessionID:    "session",
		InvocationID: invocation,
	}
}

func request(p task.Provider) createCommand {
	return createCommand{
		OperationID: "create-1",
		TaskID:      "task-1",
		Message:     "bounded task",
		Selection: task.Selection{
			Provider:    p,
			ProjectID:   "project",
			WorkspaceID: "writer",
			ModelAlias:  "selected",
			Effort:      "high",
		},
	}
}

func create(t *testing.T, s driven, p task.Provider) {
	t.Helper()
	r, err := s.Create(ctx, request(p))
	if err != nil || r.Receipt.State != task.Known {
		t.Fatalf("create: %+v %v", r, err)
	}
}

// observed stores what the provider says of the task's turn.
func observed(s driven) (task.Task, error) {
	before, err := s.route.FindTask(ctx, "task-1")
	if err != nil {
		return task.Task{}, err
	}
	current := before.Task
	seen, err := s.provider.Observe(ctx, clientport.ObserveParams{
		Binding: current.Binding(),
		At:      current.Reference(),
	})
	if err != nil {
		return task.Task{}, err
	}
	next, err := current.Observe(seen.Reference, seen.Lifecycle, seen.Result)
	if err != nil {
		return task.Task{}, err
	}
	return next, s.route.RecordObservation(ctx, repoport.RecordObservationParams{
		Snapshot: *before,
		Task:     next,
	})
}

// complete ends the task's turn with its final text.
func complete(t *testing.T, s driven) {
	t.Helper()
	got, err := observed(s)
	if err != nil || !got.Lifecycle().Terminal() || got.Result() != "final" {
		t.Fatalf("complete: %+v %v", got, err)
	}
}

func TestConcurrentClaimHasOneWinner(t *testing.T) {
	j := journal()
	intent := task.Intent{
		OperationID: "op",
		TaskID:      "task",
		Digest:      "digest",
		Action:      task.Create,
		Binding:     binding(task.Codex),
	}
	initial := restored(t, task.Stored{
		ID:      "task",
		Binding: binding(task.Codex),
		Run:     task.Run{Lifecycle: task.Unknown},
	})
	wins := 0
	var mu sync.Mutex
	var wg sync.WaitGroup
	for n := 0; n < 24; n++ {
		wg.Go(func() {
			a, err := j.AdmitTask(ctx, repoport.AdmitTaskParams{
				Intent:   intent,
				Revision: 0,
				Prepared: initial,
			})
			if err != nil {
				t.Error(err)
			}
			if a.Claimed {
				mu.Lock()
				wins++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if wins != 1 {
		t.Fatal(wins)
	}
}

// driven is a turn that Build made, driven through Apply, with the owner its
// route was selected from.
type driven struct {
	*turn
	owner *admissioncap.Capability
}

// The commands name what each action takes of the effect.
type createCommand struct {
	OperationID string
	TaskID      string
	Message     string
	Selection   task.Selection
}

type continueCommand struct {
	OperationID        string
	TaskID             string
	Message            string
	ExpectedDispatchID string
}

type messageCommand struct {
	OperationID        string
	TaskID             string
	Message            string
	ExpectedDispatchID string
}

type cancelCommand struct {
	OperationID        string
	TaskID             string
	ExpectedDispatchID string
	ExpectedReference  task.Reference
	Replaces           string
}

// command is a change of the first dispatch of the fixture's task.
type command struct {
	OperationID string
	TaskID      string
	Message     string
	Action      task.Action
}

type answer struct {
	OperationID string
	TaskID      string
	Receipt     task.Receipt
}

func (s driven) send(ctx context.Context, e capabilityport.HandoffEffect) (*answer, error) {
	receipt, err := s.Apply(ctx, e)
	if err != nil {
		if receipt != (task.Receipt{}) {
			panic("a refusal with a receipt")
		}
		return nil, err
	}
	return &answer{e.OperationID, e.TaskID, receipt}, nil
}

func (s driven) Create(ctx context.Context, c createCommand) (*answer, error) {
	return s.send(ctx, capabilityport.HandoffEffect{
		Action:      task.Create,
		OperationID: c.OperationID,
		TaskID:      c.TaskID,
		Message:     c.Message,
		Selection:   c.Selection,
	})
}

func (s driven) ContinueExact(ctx context.Context, c continueCommand) (*answer, error) {
	return s.send(ctx, capabilityport.HandoffEffect{
		Action:      task.Continue,
		OperationID: c.OperationID,
		TaskID:      c.TaskID,
		Message:     c.Message,
		DispatchID:  c.ExpectedDispatchID,
	})
}

func (s driven) MessageExact(ctx context.Context, c messageCommand) (*answer, error) {
	return s.send(ctx, capabilityport.HandoffEffect{
		Action:      task.Message,
		OperationID: c.OperationID,
		TaskID:      c.TaskID,
		Message:     c.Message,
		DispatchID:  c.ExpectedDispatchID,
	})
}

func (s driven) CancelExact(ctx context.Context, c cancelCommand) (*answer, error) {
	return s.send(ctx, capabilityport.HandoffEffect{
		Action:      task.Cancel,
		OperationID: c.OperationID,
		TaskID:      c.TaskID,
		DispatchID:  c.ExpectedDispatchID,
		Expected:    c.ExpectedReference,
		Replaces:    c.Replaces,
	})
}

func (s driven) change(ctx context.Context, c command) (*answer, error) {
	e := capabilityport.HandoffEffect{
		Action:      c.Action,
		OperationID: c.OperationID,
		TaskID:      c.TaskID,
		Message:     c.Message,
		DispatchID:  "create-1",
	}
	if c.Action == task.Cancel {
		e.Expected = reference(task.Codex, "turn-1")
	}
	return s.send(ctx, e)
}

// legacy stores and sends a change of the task's turn in the shape of one that
// names no dispatch, which journals of before still hold.
func (s driven) legacy(t *testing.T, c command) (task.Receipt, error) {
	t.Helper()
	before, err := s.route.FindTask(ctx, c.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	intent := task.Intent{
		OperationID: c.OperationID,
		TaskID:      c.TaskID,
		Action:      c.Action,
		Binding:     before.Task.Binding(),
		Expected:    before.Task.Reference(),
	}
	return s.execute(ctx, c.Message, intent, *before, "")
}

// unguarded asks for the stored answer of a change that names no dispatch.
func (s driven) unguarded(ctx context.Context, c command) error {
	_, _, err := s.replay(ctx, capabilityport.HandoffEffect{
		Action:      c.Action,
		OperationID: c.OperationID,
		TaskID:      c.TaskID,
		Message:     c.Message,
	}, "", nil)
	return err
}

// asClient is a provider as the client of a lifetime. A turn reaches nothing
// else of it.
type asClient struct {
	clientport.ProfileClient
	vendor clientport.Provider
}

func (c asClient) Supports(ctx context.Context, b task.Binding) (task.Capabilities, error) {
	return c.vendor.Supports(ctx, b)
}

func (c asClient) DispatchObserved(ctx context.Context, input clientport.DispatchObservedParams) (task.Receipt, error) {
	return c.vendor.DispatchObserved(ctx, input)
}

func (c asClient) Observe(ctx context.Context, input clientport.ObserveParams) (clientport.Observation, error) {
	return c.vendor.Observe(ctx, input)
}

func shared() *Capability {
	c, err := New(providerclient.Client{}, budgetcap.New(time.Now, systemclock.System{}))
	if err != nil {
		panic(err)
	}
	return c
}

func build(r capabilityport.SelectedJournal, a peerport.Authority, p clientport.Provider, effects bool) (driven, error) {
	built, err := shared().Build(capabilityport.BuildParams{
		Route:     r,
		Over:      asClient{vendor: p},
		Authority: a,
		Effects:   effects,
	})
	if err != nil {
		return driven{}, err
	}
	return driven{turn: built.(*turn)}, nil
}

// newService is the effect turn of the first admission of the task over j.
func newService(j repoport.AdmissionJournal, a peerport.Authority, p clientport.Provider) driven {
	return newServiceAt(j, a, p, 1)
}

// newServiceAt is the effect turn of a route that an owner of its own selected.
func newServiceAt(j repoport.AdmissionJournal, a peerport.Authority, p clientport.Provider, epoch uint64) driven {
	owner, err := admissioncap.New(j, "task-1", &taskrepo.Standing{})
	if err != nil {
		panic(err)
	}
	turnID := "initiating-turn"
	if epoch > 1 {
		turnID = "turn-of-epoch-" + strconv.FormatUint(epoch, 10)
	}
	route, err := owner.Select(selection(epoch, turnID))
	if err != nil {
		panic(err)
	}
	s, err := build(route, a, p, true)
	if err != nil {
		panic(err)
	}
	s.owner = owner
	return s
}

// following is the turn of a later admission over the same owner and provider.
func (s driven) following(t *testing.T, epoch uint64) driven {
	t.Helper()
	route, err := s.owner.Select(selection(epoch, "turn-of-epoch-"+strconv.FormatUint(epoch, 10)))
	if err != nil {
		t.Fatal(err)
	}
	next, err := build(route, s.authority, s.client.(asClient).vendor, true)
	if err != nil {
		t.Fatal(err)
	}
	next.owner = s.owner
	return next
}

// observing is the turn over the client that only reads.
func observing(t *testing.T, j repoport.AdmissionJournal, a peerport.Authority, p clientport.Provider) driven {
	t.Helper()
	_, route := ownerRoute(t, j)
	s, err := build(route, a, p, false)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestConstructorRequiresProgressAndBudgetOwners(t *testing.T) {
	within := budgetcap.New(time.Now, systemclock.System{})
	for _, deps := range []struct {
		progress clientport.ProgressRecorders
		budget   capabilityport.Budget
	}{
		{nil, within}, {providerclient.Client{}, nil},
	} {
		s, err := New(deps.progress, deps.budget)
		if s != nil || !errors.Is(err, domain.ErrUnavailable) {
			t.Fatalf("constructor: %+v %v", s, err)
		}
	}
}

func (*fakeJournal) IsFenced() bool { return false }

func (*fakeJournal) IsUnreadable() bool { return false }

type windowJournal struct {
	*fakeJournal
	afterAdmit  func()
	afterFinish func()
	admits      int
}

func (j *windowJournal) AdmitTask(ctx context.Context, p repoport.AdmitTaskParams) (*repoport.Admission, error) {
	j.admits++
	out, err := j.fakeJournal.AdmitTask(ctx, p)
	if j.afterAdmit != nil {
		j.afterAdmit()
	}
	return out, err
}

func (j *windowJournal) FinishTask(ctx context.Context, p repoport.FinishTaskParams) error {
	err := j.fakeJournal.FinishTask(ctx, p)
	if j.afterFinish != nil {
		j.afterFinish()
	}
	return err
}

type windowFixture struct {
	service   driven
	journal   *windowJournal
	authority *fakeAuthority
	vendor    *fakeProvider
	route     *admissioncap.Route
	kind      task.Provider
	action    task.Action
}

func windowSetup(t *testing.T, kind task.Provider, action task.Action) *windowFixture {
	t.Helper()
	_, _, baseAuthority, baseProvider := setup(kind)
	f := &windowFixture{
		journal:   &windowJournal{fakeJournal: journal()},
		authority: baseAuthority,
		vendor:    baseProvider,
		kind:      kind,
		action:    action,
	}
	owner, route := ownerRoute(t, f.journal)
	f.route = route
	selectService := func() {
		var err error
		f.service, err = build(f.route, f.authority, f.vendor, true)
		if err != nil {
			t.Fatal(err)
		}
	}
	selectService()
	if action != task.Create {
		create(t, f.service, kind)
		complete(t, f.service)
		var err error
		f.route, err = owner.Select(selection(2, "fresh-coding-turn"))
		if err != nil {
			t.Fatal(err)
		}
		selectService()
		f.vendor.receipt.Reference = reference(kind, "turn-2")
	}
	return f
}

func (f *windowFixture) operationID() string {
	if f.action == task.Create {
		return "create-1"
	}
	return "follow-up"
}

func (f *windowFixture) mutate() (*answer, error) {
	if f.action == task.Create {
		out, err := f.service.Create(ctx, request(f.kind))
		if out == nil {
			return nil, err
		}
		return &answer{out.OperationID, out.TaskID, out.Receipt}, err
	}
	if f.action == task.Continue {
		out, err := f.service.ContinueExact(ctx, continueCommand{"follow-up", "task-1", "next", "create-1"})
		if out == nil {
			return nil, err
		}
		return &answer{out.OperationID, out.TaskID, out.Receipt}, err
	}
	return nil, domain.ErrUnsupported
}

func windowCases() []struct {
	name   string
	kind   task.Provider
	action task.Action
} {
	return []struct {
		name   string
		kind   task.Provider
		action task.Action
	}{
		{"codex create", task.Codex, task.Create},
		{"codex continue", task.Codex, task.Continue},
	}
}

// sum is the identity that exactly these canonical bytes have.
func sum(canonical []byte) string {
	digest := sha256.Sum256(canonical)
	return hex.EncodeToString(digest[:])
}

// The existing atomic memory journal is policy evidence only. These tests do
// not prove filesystem durability, host/process lifetime or provider capability.

func selection(epoch uint64, turn string) task.CurrentBinding {
	return task.CurrentBinding{
		OwnerID:       "owner",
		SessionID:     "authority-session",
		TaskID:        "task-1",
		TaskEpoch:     epoch,
		ParticipantID: "coding-participant",
		TurnID:        turn,
	}
}

func ownedService(t *testing.T, r *admissioncap.Route, a *fakeAuthority, f *fakeProvider) driven {
	t.Helper()
	s, err := build(r, a, f, true)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func ownerRoute(t *testing.T, j repoport.AdmissionJournal) (*admissioncap.Capability, *admissioncap.Route) {
	t.Helper()
	o, err := admissioncap.New(j, "task-1", &taskrepo.Standing{})
	if err != nil {
		t.Fatal(err)
	}
	r, err := o.Select(selection(1, "initiating-turn"))
	if err != nil {
		t.Fatal(err)
	}
	return o, r
}

func current(r capabilityport.CurrentTaskAdmission) (*task.CurrentBinding, error) {
	var out *task.CurrentBinding
	err := r.WithCurrent(ctx, func(b *task.CurrentBinding) error {
		if b != nil {
			copy := *b
			out = &copy
		}
		return nil
	})
	return out, err
}

func requireAbsent(t *testing.T, r capabilityport.CurrentTaskAdmission, unavailable bool) {
	t.Helper()
	b, err := current(r)
	if b != nil || (unavailable && !errors.Is(err, domain.ErrUnavailable)) || (!unavailable && err != nil) {
		t.Fatalf("admission=%+v error=%v unavailable=%v", b, err, unavailable)
	}
}

func requireActive(t *testing.T, r *admissioncap.Route) {
	t.Helper()
	b, err := current(r)
	if err != nil || b == nil || *b != r.Selection() {
		t.Fatalf("admission=%+v error=%v", b, err)
	}
}

func await(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(3 * time.Second):
		t.Fatal("test-owned writer did not reach barrier")
	}
}

func awaitError(t *testing.T, result <-chan error) error {
	t.Helper()
	select {
	case err := <-result:
		return err
	case <-time.After(3 * time.Second):
		t.Fatal("test-owned writer did not return")
		return nil
	}
}

type blockedJournal struct {
	*fakeJournal
	admit   bool
	finish  bool
	entered chan struct{}
	release chan struct{}
}

func (j *blockedJournal) AdmitTask(c context.Context, p repoport.AdmitTaskParams) (*repoport.Admission, error) {
	if j.admit {
		close(j.entered)
		<-j.release
	}
	return j.fakeJournal.AdmitTask(c, p)
}

func (j *blockedJournal) FinishTask(c context.Context, p repoport.FinishTaskParams) error {
	if j.finish {
		close(j.entered)
		<-j.release
	}
	return j.fakeJournal.FinishTask(c, p)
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
