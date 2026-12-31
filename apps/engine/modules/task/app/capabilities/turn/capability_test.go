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

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/intent"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
)

// These providers and atomic in-memory journals prove application policy only.
// They do not qualify durable filesystem publication, a native host or a provider.
// CPU policy fixtures: real turn and Owner over an atomic memory journal; no
// native persistence, CLI/provider operation or actual parent Chat qualification.

var ctx = context.Background()

type fakeJournal struct {
	repo.AdmissionJournal                            // what no test here reaches
	mu                                               sync.Mutex
	tasks                                            map[string]repo.Snapshot
	ops                                              map[string]repo.Operation
	lineage                                          map[string]task.Reference
	failAdmit, failFinish, failObserve, failProgress bool
}

func journal() *fakeJournal {
	return &fakeJournal{tasks: map[string]repo.Snapshot{}, ops: map[string]repo.Operation{}, lineage: map[string]task.Reference{}}
}

func (j *fakeJournal) Lookup(_ context.Context, id string) (*repo.Operation, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	op, ok := j.ops[id]
	if !ok {
		return nil, nil
	}
	return &op, nil
}

func (j *fakeJournal) Read(_ context.Context, id string) (*repo.Snapshot, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	s, ok := j.tasks[id]
	if !ok {
		return nil, nil
	}
	return &s, nil
}

func (j *fakeJournal) Admit(_ context.Context, i task.Intent, revision uint64, initial task.Task) (*repo.Admission, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if op, ok := j.ops[i.OperationID]; ok {
		return &repo.Admission{Operation: op, Snapshot: j.tasks[i.TaskID]}, nil
	}
	snapshot, exists := j.tasks[i.TaskID]
	if (i.Action == task.Create && exists) || (i.Action != task.Create && !exists) || snapshot.Revision != revision {
		return nil, task.ErrConflict
	}
	if snapshot.Pending != "" {
		return nil, task.ErrUnknown
	}
	if !exists {
		snapshot.Task = initial
	}
	snapshot.Task.Admission = initial.Admission
	snapshot.Pending = i.OperationID
	snapshot.Revision++
	op := repo.Operation{Intent: i, Receipt: task.Receipt{State: task.Uncertain}}
	j.ops[i.OperationID] = op
	j.tasks[i.TaskID] = snapshot
	if j.failAdmit {
		return nil, errors.New("lost admit acknowledgement")
	}
	return &repo.Admission{Operation: op, Snapshot: snapshot, Claimed: true}, nil
}

func (j *fakeJournal) Progress(_ context.Context, id string, ref task.Reference) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	op := j.ops[id]
	s := j.tasks[op.Intent.TaskID]
	if s.Pending != id || !j.lineage[id].Extend(ref, op.Intent.Binding.Provider) {
		return task.ErrIdentity
	}
	j.lineage[id] = ref
	op.Lineage = ref
	j.ops[id] = op
	if j.failProgress {
		return errors.New("lost progress acknowledgement")
	}
	return nil
}

func (j *fakeJournal) Finish(_ context.Context, id string, r task.Receipt, next task.Task) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	op := j.ops[id]
	s := j.tasks[op.Intent.TaskID]
	if s.Pending != id || op.Settled {
		return task.ErrConflict
	}
	if r.State == task.Known && op.Intent.Action != task.Deliver && !j.lineage[id].Extend(r.Reference, op.Intent.Binding.Provider) {
		return task.ErrIdentity
	}
	op.Receipt = r
	op.Settled = true
	s.Task = next
	s.Pending = ""
	s.Revision++
	j.ops[id] = op
	j.tasks[next.ID] = s
	if j.failFinish {
		return errors.New("lost finish acknowledgement")
	}
	return nil
}

func (j *fakeJournal) Observe(_ context.Context, before repo.Snapshot, next task.Task) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	s := j.tasks[next.ID]
	if j.failObserve || s.Revision != before.Revision || s.Pending != "" || s.Task.Reference != next.Reference {
		return task.ErrConflict
	}
	s.Task = next
	s.Revision++
	j.tasks[next.ID] = s
	if next.Lifecycle.Terminal() {
		op := j.ops[next.DispatchID]
		op.Receipt.Lifecycle, op.Receipt.Result = next.Lifecycle, next.Result
		j.ops[next.DispatchID] = op
	}
	return nil
}

type fakeAuthority struct {
	mu             sync.Mutex
	binding        task.Binding
	denied         bool
	checks, denyAt int
}

func binding(p task.Provider) task.Binding {
	return task.Binding{Provider: p, ProfileID: "dev", HostID: "host-A", ProjectID: "project", WorkspaceID: "writer", Project: task.Root{Path: "/fixture/project", Device: "1", Inode: "2", GitCommonDirectory: "/fixture/project/.git"}, Writer: task.Root{Path: "/fixture/writer", Device: "1", Inode: "3", GitCommonDirectory: "/fixture/project/.git"}, ModelAlias: "selected", Model: "installed-model", Effort: "high", ConfigDigest: "config-A"}
}

func (a *fakeAuthority) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return a.binding, nil
}

func (a *fakeAuthority) Recheck(context.Context, task.Binding) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.checks++
	if a.denied || (a.denyAt > 0 && a.checks >= a.denyAt) {
		return task.ErrState
	}
	return nil
}

type fakeProvider struct {
	calls, reads        int
	caps                task.Capabilities
	receipt             task.Receipt
	dispatchErr         error
	observation         client.Observation
	progress            []task.Reference
	ignoreProgressError bool
	dispatch            func(func(task.Reference) error)
}

func (p *fakeProvider) Supports(context.Context, task.Binding) (task.Capabilities, error) {
	return p.caps, nil
}

func (p *fakeProvider) DispatchObserved(_ context.Context, _ client.Dispatch, progress func(task.Reference) error, _ func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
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

func (p *fakeProvider) Observe(context.Context, task.Binding, task.Reference) (client.Observation, error) {
	p.reads++
	return p.observation, nil
}

func setup(p task.Provider) (driven, *fakeJournal, *fakeAuthority, *fakeProvider) {
	ref := reference(p, "turn-1")
	provider := &fakeProvider{caps: task.Capabilities{Create: true, Continue: p == task.Codex, Resume: p == task.Claude, Message: p == task.Codex, Cancel: p == task.Codex}, receipt: task.Receipt{State: task.Known, Reference: ref, Lifecycle: task.Running}, observation: client.Observation{Reference: ref, Lifecycle: task.Completed, Result: "final"}}
	j := journal()
	a := &fakeAuthority{binding: binding(p)}
	return newService(j, a, provider), j, a, provider
}

func reference(p task.Provider, turn string) task.Reference {
	if p == task.Codex {
		return task.Reference{ThreadID: "thread", TurnID: turn}
	}
	invocation := turn
	if turn == "turn-1" {
		invocation = "create-1"
	}
	if turn == "turn-2" {
		invocation = "follow-up"
	}
	return task.Reference{SessionID: "session", InvocationID: invocation}
}

func request(p task.Provider) createCommand {
	return createCommand{OperationID: "create-1", TaskID: "task-1", Message: "bounded task", Selection: task.Selection{Provider: p, ProjectID: "project", WorkspaceID: "writer", ModelAlias: "selected", Effort: "high"}}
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
	before, err := s.route.Read(ctx, "task-1")
	if err != nil {
		return task.Task{}, err
	}
	current := before.Task
	seen, err := s.provider.Observe(ctx, current.Binding, current.Reference)
	if err != nil {
		return task.Task{}, err
	}
	next, err := current.Observe(seen.Reference, seen.Lifecycle, seen.Result)
	if err != nil {
		return task.Task{}, err
	}
	return next, s.route.Observe(ctx, *before, next)
}

// complete ends the task's turn with its final text.
func complete(t *testing.T, s driven) {
	t.Helper()
	got, err := observed(s)
	if err != nil || !got.Lifecycle.Terminal() || got.Result != "final" {
		t.Fatalf("complete: %+v %v", got, err)
	}
}

func TestConcurrentClaimHasOneWinner(t *testing.T) {
	j := journal()
	intent := task.Intent{OperationID: "op", TaskID: "task", Digest: "digest", Action: task.Create, Binding: binding(task.Codex)}
	initial := task.Task{ID: "task"}
	wins := 0
	var mu sync.Mutex
	var wg sync.WaitGroup
	for n := 0; n < 24; n++ {
		wg.Go(func() {
			a, err := j.Admit(ctx, intent, 0, initial)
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
	owner *taskrepo.Owner
}

// The commands name what each action takes of the effect.
type createCommand struct {
	OperationID, TaskID, Message string
	Selection                    task.Selection
}

type continueCommand struct {
	OperationID, TaskID, Message, ExpectedDispatchID string
}

type messageCommand struct {
	OperationID, TaskID, Message, ExpectedDispatchID string
}

type cancelCommand struct {
	OperationID, TaskID, ExpectedDispatchID string
	ExpectedReference                       task.Reference
	Replaces                                string
}

// command is a change of the first dispatch of the fixture's task.
type command struct {
	OperationID, TaskID, Message string
	Action                       task.Action
}

type answer struct {
	OperationID, TaskID string
	Receipt             task.Receipt
}

func (s driven) send(ctx context.Context, e capability.HandoffEffect) (*answer, error) {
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
	return s.send(ctx, capability.HandoffEffect{Action: task.Create, OperationID: c.OperationID, TaskID: c.TaskID, Message: c.Message, Selection: c.Selection})
}

func (s driven) ContinueExact(ctx context.Context, c continueCommand) (*answer, error) {
	return s.send(ctx, capability.HandoffEffect{Action: task.Continue, OperationID: c.OperationID, TaskID: c.TaskID, Message: c.Message, DispatchID: c.ExpectedDispatchID})
}

func (s driven) MessageExact(ctx context.Context, c messageCommand) (*answer, error) {
	return s.send(ctx, capability.HandoffEffect{Action: task.Message, OperationID: c.OperationID, TaskID: c.TaskID, Message: c.Message, DispatchID: c.ExpectedDispatchID})
}

func (s driven) CancelExact(ctx context.Context, c cancelCommand) (*answer, error) {
	return s.send(ctx, capability.HandoffEffect{Action: task.Cancel, OperationID: c.OperationID, TaskID: c.TaskID, DispatchID: c.ExpectedDispatchID, Expected: c.ExpectedReference, Replaces: c.Replaces})
}

func (s driven) change(ctx context.Context, c command) (*answer, error) {
	e := capability.HandoffEffect{Action: c.Action, OperationID: c.OperationID, TaskID: c.TaskID, Message: c.Message, DispatchID: "create-1"}
	if c.Action == task.Cancel {
		e.Expected = reference(task.Codex, "turn-1")
	}
	return s.send(ctx, e)
}

// legacy stores and sends a change of the task's turn in the shape of one that
// names no dispatch, which journals of before still hold.
func (s driven) legacy(t *testing.T, c command) (task.Receipt, error) {
	t.Helper()
	before, err := s.route.Read(ctx, c.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	intent := task.Intent{OperationID: c.OperationID, TaskID: c.TaskID, Action: c.Action, Binding: before.Task.Binding, Expected: before.Task.Reference}
	return s.execute(ctx, c.Message, intent, *before, "")
}

// unguarded asks for the stored answer of a change that names no dispatch.
func (s driven) unguarded(ctx context.Context, c command) error {
	_, _, err := s.replay(ctx, capability.HandoffEffect{Action: c.Action, OperationID: c.OperationID, TaskID: c.TaskID, Message: c.Message}, "", nil)
	return err
}

// asClient is a provider as the client of a lifetime. A turn reaches nothing
// else of it.
type asClient struct {
	client.ProfileClient
	provider client.Provider
}

func (c asClient) Supports(ctx context.Context, b task.Binding) (task.Capabilities, error) {
	return c.provider.Supports(ctx, b)
}

func (c asClient) DispatchObserved(ctx context.Context, d client.Dispatch, progress func(task.Reference) error, record func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	return c.provider.DispatchObserved(ctx, d, progress, record)
}

func (c asClient) Observe(ctx context.Context, b task.Binding, at task.Reference) (client.Observation, error) {
	return c.provider.Observe(ctx, b, at)
}

func shared() *Capability {
	c, err := New(intent.Fingerprint, providerclient.NewProgress, budget.New(time.Now, context.WithDeadline))
	if err != nil {
		panic(err)
	}
	return c
}

func build(r repo.SelectedJournal, a peer.Authority, p client.Provider, effects bool) (driven, error) {
	built, err := shared().Build(r, asClient{provider: p}, a, effects)
	if err != nil {
		return driven{}, err
	}
	return driven{turn: built.(*turn)}, nil
}

// newService is the effect turn of the first admission of the task over j.
func newService(j repo.AdmissionJournal, a peer.Authority, p client.Provider) driven {
	return newServiceAt(j, a, p, 1)
}

// newServiceAt is the effect turn of a route that an owner of its own selected.
func newServiceAt(j repo.AdmissionJournal, a peer.Authority, p client.Provider, epoch uint64) driven {
	owner, err := taskrepo.New(j, "task-1")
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
	next, err := build(route, s.authority, s.client.(asClient).provider, true)
	if err != nil {
		t.Fatal(err)
	}
	next.owner = s.owner
	return next
}

// observing is the turn over the client that only reads.
func observing(t *testing.T, j repo.AdmissionJournal, a peer.Authority, p client.Provider) driven {
	t.Helper()
	_, route := ownerRoute(t, j)
	s, err := build(route, a, p, false)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestConstructorRequiresProgressAndFingerprintOwners(t *testing.T) {
	within := budget.New(time.Now, context.WithDeadline)
	for _, deps := range []struct {
		hash     client.Fingerprint
		progress client.ProgressFactory
		budget   capability.Budget
	}{
		{nil, providerclient.NewProgress, within}, {intent.Fingerprint, nil, within}, {intent.Fingerprint, providerclient.NewProgress, nil},
	} {
		s, err := New(deps.hash, deps.progress, deps.budget)
		if s != nil || !errors.Is(err, task.ErrUnavailable) {
			t.Fatalf("constructor: %+v %v", s, err)
		}
	}
}

func (*fakeJournal) Fenced() bool { return false }

func (*fakeJournal) Unreadable() bool { return false }

func (j *fakeJournal) Invalidate(_ context.Context, before repo.Snapshot) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	current, ok := j.tasks[before.Task.ID]
	if !ok || current.Revision != before.Revision || current.Task.Admission.Binding != before.Task.Admission.Binding {
		return task.ErrConflict
	}
	current.Task.Admission.State = task.AdmissionRevoked
	current.Revision++
	j.tasks[before.Task.ID] = current
	if j.failFinish {
		return errors.New("lost revoke acknowledgement")
	}
	return nil
}

type windowJournal struct {
	*fakeJournal
	afterAdmit, afterFinish func()
	admits                  int
}

func (j *windowJournal) Admit(ctx context.Context, i task.Intent, revision uint64, prepared task.Task) (*repo.Admission, error) {
	j.admits++
	out, err := j.fakeJournal.Admit(ctx, i, revision, prepared)
	if j.afterAdmit != nil {
		j.afterAdmit()
	}
	return out, err
}

func (j *windowJournal) Finish(ctx context.Context, id string, r task.Receipt, next task.Task) error {
	err := j.fakeJournal.Finish(ctx, id, r, next)
	if j.afterFinish != nil {
		j.afterFinish()
	}
	return err
}

type windowFixture struct {
	service   driven
	journal   *windowJournal
	authority *fakeAuthority
	provider  *fakeProvider
	route     *taskrepo.Route
	kind      task.Provider
	action    task.Action
}

func windowSetup(t *testing.T, kind task.Provider, action task.Action) *windowFixture {
	t.Helper()
	_, _, baseAuthority, baseProvider := setup(kind)
	f := &windowFixture{journal: &windowJournal{fakeJournal: journal()},
		authority: baseAuthority,
		provider:  baseProvider, kind: kind, action: action}
	owner, route := ownerRoute(t, f.journal)
	f.route = route
	selectService := func() {
		var err error
		f.service, err = build(f.route, f.authority, f.provider, true)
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
		f.provider.receipt.Reference = reference(kind, "turn-2")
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
	return nil, task.ErrUnsupported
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
	return task.CurrentBinding{OwnerID: "owner", SessionID: "authority-session", TaskID: "task-1", TaskEpoch: epoch, ParticipantID: "coding-participant", TurnID: turn}
}

func ownedService(t *testing.T, r *taskrepo.Route, a *fakeAuthority, f *fakeProvider) driven {
	t.Helper()
	s, err := build(r, a, f, true)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func ownerRoute(t *testing.T, j repo.AdmissionJournal) (*taskrepo.Owner, *taskrepo.Route) {
	t.Helper()
	o, err := taskrepo.New(j, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	r, err := o.Select(selection(1, "initiating-turn"))
	if err != nil {
		t.Fatal(err)
	}
	return o, r
}

func current(r repo.CurrentTaskAdmission) (*task.CurrentBinding, error) {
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

func requireAbsent(t *testing.T, r repo.CurrentTaskAdmission, unavailable bool) {
	t.Helper()
	b, err := current(r)
	if b != nil || (unavailable && !errors.Is(err, task.ErrUnavailable)) || (!unavailable && err != nil) {
		t.Fatalf("admission=%+v error=%v unavailable=%v", b, err, unavailable)
	}
}

func requireActive(t *testing.T, r *taskrepo.Route) {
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
	admit, finish, invalidate    bool
	entered, release             chan struct{}
	revokeEntered, revokeRelease chan struct{}
}

func (j *blockedJournal) Admit(c context.Context, i task.Intent, v uint64, next task.Task) (*repo.Admission, error) {
	if j.admit {
		close(j.entered)
		<-j.release
	}
	return j.fakeJournal.Admit(c, i, v, next)
}

func (j *blockedJournal) Finish(c context.Context, id string, receipt task.Receipt, next task.Task) error {
	if j.finish {
		close(j.entered)
		<-j.release
	}
	return j.fakeJournal.Finish(c, id, receipt, next)
}

func (j *blockedJournal) Invalidate(c context.Context, before repo.Snapshot) error {
	if j.invalidate {
		close(j.revokeEntered)
		<-j.revokeRelease
	}
	return j.fakeJournal.Invalidate(c, before)
}
