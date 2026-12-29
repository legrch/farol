//go:build darwin || linux

package workflow_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	tasksvc "github.com/legrch/farol/apps/engine/modules/task/app/services/task"
	app "github.com/legrch/farol/apps/engine/modules/task/app/services/workflow"
	task "github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/intent"
	repo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	workflowrt "github.com/legrch/farol/apps/engine/modules/task/infra/workflow"
	"golang.org/x/sys/unix"
)

// These fixtures compose the production Task owner, DTO facade and disposable
// filesystem adapter. Providers, authority and parent delivery are controlled.
// They do not qualify a live provider, native executor or power-loss durability.

var testContext = context.Background()

type controlledAuthority struct {
	binding      task.Binding
	parentClosed bool
}

func (a *controlledAuthority) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return a.binding, nil
}

func (*controlledAuthority) Recheck(context.Context, task.Binding) error { return nil }

func (a *controlledAuthority) RecheckParent(_ context.Context, p task.Parent) error {
	if a.parentClosed || p != (task.Parent{ThreadID: "parent", TurnID: "parent-turn"}) {
		return task.ErrState
	}
	return nil
}

type controlledProvider struct {
	provider        task.Provider
	dispatches      []client.Dispatch
	observations    map[task.Reference]client.Observation
	lostDispatchACK map[string]bool
	immediate       map[string]client.Observation
	reads           int
}

func (*controlledProvider) Supports(_ context.Context, b task.Binding) (task.Capabilities, error) {
	return task.Capabilities{Create: true, Continue: b.Provider == task.Codex, Resume: b.Provider == task.Claude, Message: true, Cancel: true}, nil
}

func (p *controlledProvider) DispatchObserved(_ context.Context, d client.Dispatch, progress func(task.Reference) error, _ func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	p.dispatches = append(p.dispatches, d)
	ref := task.Reference{ThreadID: "provider-" + d.Intent.TaskID, TurnID: d.Intent.OperationID}
	if d.Intent.Binding.Provider == task.Claude {
		ref = task.Reference{SessionID: "provider-" + d.Intent.TaskID, InvocationID: d.Intent.OperationID}
	}
	if d.Intent.Action == task.Cancel || d.Intent.Action == task.Message {
		ref = d.Intent.Expected
	}
	if err := progress(ref); err != nil {
		return task.Receipt{}, err
	}
	r := task.Receipt{State: task.Known, Reference: ref, Lifecycle: task.Running}
	if d.Intent.Action == task.Cancel {
		r.CancelRequested = true
	}
	if terminal, ok := p.immediate[d.Intent.TaskID]; ok && d.Intent.Action == task.Create {
		r.Lifecycle, r.Result = terminal.Lifecycle, terminal.Result
	}
	if p.lostDispatchACK[d.Intent.TaskID] {
		return task.Receipt{}, task.ErrUnknown
	}
	return r, nil
}

func (p *controlledProvider) Observe(_ context.Context, _ task.Binding, ref task.Reference) (client.Observation, error) {
	p.reads++
	if o, ok := p.observations[ref]; ok {
		return o, nil
	}
	return client.Observation{Reference: ref, Lifecycle: task.Running}, nil
}

func (p *controlledProvider) settle(taskID, operationID string, state task.Lifecycle, output string) {
	r := task.Reference{ThreadID: "provider-" + taskID, TurnID: operationID}
	if p.provider == task.Claude {
		r = task.Reference{SessionID: "provider-" + taskID, InvocationID: operationID}
	}
	p.observations[r] = client.Observation{Reference: r, Lifecycle: state, Result: output}
}

type delivered struct {
	parent      task.Parent
	operationID string
	reference   task.Reference
	text        string
}

type controlledDelivery struct {
	sends   []delivered
	lostACK bool
}

func (d *controlledDelivery) Send(_ context.Context, parent task.Parent, id string, ref task.Reference, text string) (task.Receipt, error) {
	d.sends = append(d.sends, delivered{parent, id, ref, text})
	if d.lostACK {
		return task.Receipt{}, task.ErrUnknown
	}
	return task.Receipt{State: task.Known, Reference: ref}, nil
}

// Faults execute the real journal mutation once, then hide its ACK. This tests
// retained evidence after an application-level ambiguous reply, not disk faults.
type journalFaults struct {
	repoport.AdmissionJournal
	admit, finish, observe bool
}

func (j *journalFaults) Admit(ctx context.Context, i task.Intent, rev uint64, next task.Task) (*repoport.Admission, error) {
	a, err := j.AdmissionJournal.Admit(ctx, i, rev, next)
	if err == nil && j.admit {
		j.admit = false
		return nil, task.ErrUnknown
	}
	return a, err
}

func (j *journalFaults) Finish(ctx context.Context, id string, r task.Receipt, next task.Task) error {
	err := j.AdmissionJournal.Finish(ctx, id, r, next)
	if err == nil && j.finish {
		j.finish = false
		return task.ErrUnknown
	}
	return err
}

func (j *journalFaults) Observe(ctx context.Context, before repoport.Snapshot, next task.Task) error {
	err := j.AdmissionJournal.Observe(ctx, before, next)
	if err == nil && j.observe {
		j.observe = false
		return task.ErrUnknown
	}
	return err
}

type childRoute struct {
	owner   *repo.Owner
	route   *repo.Route
	service *tasksvc.Service
	facade  *control.Contract
}

type dtoTasks struct {
	children           map[string]childRoute
	followupOperations map[string]childRoute
	journal            repoport.Journal
}

func mappedReference(r control.Reference) task.Reference {
	return task.Reference{SessionID: r.SessionID, ThreadID: r.ThreadID, TurnID: r.TurnID, InvocationID: r.InvocationID}
}

func mappedLifecycle(l control.Lifecycle) wf.State {
	switch l {
	case control.Running:
		return wf.Running
	case control.Completed:
		return wf.Completed
	case control.Failed:
		return wf.Failed
	case control.NeedsInput:
		return wf.NeedsInput
	case control.Interrupted:
		return wf.Cancelled
	case control.Refused:
		return wf.Unavailable
	default:
		return wf.Unknown
	}
}

func mappedReceipt(s control.ReceiptState) wf.ReceiptState {
	switch s {
	case control.Known:
		return wf.ReceiptKnown
	case control.Rejected:
		return wf.ReceiptRefused
	default:
		return wf.ReceiptUnknown
	}
}

func mappedMutation(r *control.MutationResponse, action string) wf.Record {
	return wf.Record{Found: true, TaskID: r.TaskID, OperationID: r.OperationID, Action: action, State: mappedReceipt(r.Receipt.State), Outcome: mappedLifecycle(r.Receipt.Lifecycle), Reference: mappedReference(r.Receipt.Reference), Output: r.Receipt.Result, CancelRequested: r.Receipt.CancelRequested}
}

func (a *dtoTasks) Read(ctx context.Context, taskID, opID string) (wf.Record, error) {
	child := a.children[taskID]
	if follow, ok := a.followupOperations[opID]; ok {
		child = follow
	}
	r, err := child.facade.Operation(ctx, control.OperationRequest{OperationID: opID})
	if err != nil {
		var failure *control.Failure
		if errors.As(err, &failure) && failure.Code == "TASK_NOT_FOUND" {
			return wf.Record{}, nil
		}
		return wf.Record{}, err
	}
	return wf.Record{Found: true, TaskID: r.TaskID, OperationID: r.OperationID, Action: string(r.Action), State: mappedReceipt(r.Receipt.State), Outcome: mappedLifecycle(r.Receipt.Lifecycle), Reference: mappedReference(r.Receipt.Reference), Output: r.Receipt.Result, CancelRequested: r.Receipt.CancelRequested}, nil
}

func selected(s capability.WorkflowSelection) control.Selection {
	return control.Selection{Provider: control.Provider(s.Provider), ProjectID: s.ProjectID, WorkspaceID: s.WorkspaceID, ModelAlias: s.ModelAlias, Effort: s.Effort}
}

func (a *dtoTasks) Resolve(ctx context.Context, s capability.WorkflowSelection) (map[wf.Capability]bool, error) {
	for _, child := range a.children {
		r, err := child.facade.Resolve(ctx, control.ResolveRequest{Selection: selected(s)})
		if err != nil {
			return nil, err
		}
		c := r.Capabilities
		return map[wf.Capability]bool{wf.CapabilityCreate: c.Create, wf.CapabilityContinue: c.Continue, wf.CapabilityResume: c.Resume, wf.CapabilityCancel: c.Cancel, wf.CapabilityMessage: c.Message}, nil
	}
	return nil, wf.ErrWorkflowUnavailable
}

func (a *dtoTasks) Create(ctx context.Context, l capability.WorkflowLaunch) (wf.Record, error) {
	r, err := a.children[l.TaskID].facade.Create(ctx, control.CreateRequest{OperationID: l.OperationID, TaskID: l.TaskID, Message: l.Message, Selection: selected(l.Selection), Parent: control.Parent{ThreadID: l.Parent.ThreadID, TurnID: l.Parent.TurnID}})
	if err != nil {
		return wf.Record{}, err
	}
	return mappedMutation(r, "create"), nil
}

func (a *dtoTasks) Observe(ctx context.Context, taskID string) (capability.WorkflowResult, error) {
	r, err := a.children[taskID].facade.Result(ctx, control.TaskRequest{TaskID: taskID})
	if err != nil {
		return capability.WorkflowResult{}, err
	}
	return capability.WorkflowResult{TaskID: r.TaskID, DispatchID: r.DispatchID, Reference: mappedReference(r.Reference), Outcome: mappedLifecycle(r.Lifecycle), Output: r.Text, Retained: r.Retained}, nil
}

// exactTarget is sufficient only under this fixture's exclusive synchronous
// writer. Integration requires Task-owned atomic CancelExact/DeliverExact; a
// separate snapshot check cannot provide that guarantee to concurrent writers.
func (a *dtoTasks) exactTarget(ctx context.Context, target capability.WorkflowTarget) error {
	snapshot, err := a.journal.Read(ctx, target.TaskID)
	if err != nil {
		return err
	}
	if snapshot == nil || snapshot.Task.DispatchID != target.ExpectedDispatchID || (task.Reference{SessionID: snapshot.Task.Reference.SessionID, ThreadID: snapshot.Task.Reference.ThreadID, TurnID: snapshot.Task.Reference.TurnID, InvocationID: snapshot.Task.Reference.InvocationID}) != target.Reference {
		return wf.ErrWorkflowIdentity
	}
	return nil
}

func (a *dtoTasks) Cancel(ctx context.Context, target capability.WorkflowTarget) (wf.Record, error) {
	if err := a.exactTarget(ctx, target); err != nil {
		return wf.Record{}, err
	}
	r, err := a.children[target.TaskID].facade.Cancel(ctx, control.CancelRequest{TaskID: target.TaskID, OperationID: target.OperationID})
	if err != nil {
		return wf.Record{}, err
	}
	return mappedMutation(r, "cancel"), nil
}

func (a *dtoTasks) Deliver(ctx context.Context, target capability.WorkflowTarget) (wf.Record, error) {
	if err := a.exactTarget(ctx, target); err != nil {
		return wf.Record{}, err
	}
	// Published control currently has no Deliver method. This explicit seam uses
	// the SAME selected production service; boot still needs a published facade.
	_, err := a.children[target.TaskID].service.Deliver(ctx, tasksvc.DeliverCommand{TaskID: target.TaskID, OperationID: target.OperationID})
	if err != nil {
		return wf.Record{}, err
	}
	return a.Read(ctx, target.TaskID, target.OperationID)
}

func (a *dtoTasks) followup(ctx context.Context, f wf.Followup) (wf.Record, error) {
	child := a.children[f.TaskID]
	if follow, ok := a.followupOperations[f.OperationID]; ok {
		child = follow
	}
	var r *control.MutationResponse
	var err error
	action := "continue"
	if f.Resume {
		action = "resume"
		r, err = child.facade.ResumeExact(ctx, control.ResumeExactRequest{TaskID: f.TaskID, OperationID: f.OperationID, ExpectedDispatchID: f.ExpectedDispatchID, Message: f.Message})
	} else {
		r, err = child.facade.ContinueExact(ctx, control.ContinueExactRequest{TaskID: f.TaskID, OperationID: f.OperationID, ExpectedDispatchID: f.ExpectedDispatchID, Message: f.Message})
	}
	if err != nil {
		return wf.Record{}, err
	}
	return mappedMutation(r, action), nil
}

type controlledComposer struct {
	blocked  map[string]bool
	provider task.Provider
}

func (c *controlledComposer) Compose(_ context.Context, step wf.Step, deps map[string]string) (capability.WorkflowSelection, string, error) {
	if c.blocked[step.ID] {
		return capability.WorkflowSelection{}, "", wf.ErrWorkflowUnavailable
	}
	message := strings.ToUpper(step.ID)
	if len(step.Dependencies) > 0 {
		parts := make([]string, 0, len(step.Dependencies))
		for _, id := range step.Dependencies {
			parts = append(parts, deps[id])
		}
		message = strings.Join(parts, "+")
	}
	return capability.WorkflowSelection{Provider: string(c.provider), ProjectID: "project", WorkspaceID: "writer", ModelAlias: "selected", Effort: "high"}, message, nil
}

type controlledAdmission struct {
	authority *controlledAuthority
	calls     int
}

func (a *controlledAdmission) Do(ctx context.Context, parent wf.Parent, _ string, effect func() error) error {
	if err := a.authority.RecheckParent(ctx, task.Parent{ThreadID: parent.ThreadID, TurnID: parent.TurnID}); err != nil {
		return err
	}
	a.calls++
	return effect() // Controlled, synchronous at-most-once callback; no production grant claim.
}

type composition struct {
	trace     *traceEffectProbe
	t         *testing.T
	root      repo.FilesystemRoot
	journal   *repo.Filesystem
	faults    *journalFaults
	authority *controlledAuthority
	provider  *controlledProvider
	delivery  *controlledDelivery
	composer  *controlledComposer
	admission *controlledAdmission
	tasks     *dtoTasks
	workflow  *app.Service
	plan      wf.Plan
}

func fixturePlan(ids ...string) wf.Plan {
	p := wf.Plan{ID: "finite-example", Parent: wf.Parent{ThreadID: "parent", TurnID: "parent-turn"}}
	for _, id := range ids {
		p.Steps = append(p.Steps, wf.Step{ID: id, TaskID: "task-" + id, OperationID: "create-" + id, CancelOperationID: "cancel-" + id, DeliveryOperationID: "deliver-" + id, Required: []wf.Capability{wf.CapabilityCreate}, Output: wf.Output{Kind: wf.OutputText, MaxBytes: 1024}})
	}
	return p
}

func newComposition(t *testing.T, plan wf.Plan) *composition {
	return newCompositionFor(t, plan, task.Codex)
}

func newCompositionFor(t *testing.T, plan wf.Plan, kind task.Provider) *composition {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	var stat unix.Stat_t
	if err = unix.Lstat(path, &stat); err != nil {
		t.Fatal(err)
	}
	f := &composition{t: t, plan: plan, root: repo.FilesystemRoot{ProfileID: "workflow-fixture", Path: path, Device: uint64(stat.Dev), Inode: uint64(stat.Ino)}}
	f.authority = &controlledAuthority{binding: task.Binding{Provider: kind, ProfileID: f.root.ProfileID, HostID: "controlled-host", ProjectID: "project", WorkspaceID: "writer", Project: task.Root{Path: "/fixture/project", Device: "1", Inode: "2", GitCommonDirectory: "/fixture/project/.git"}, Writer: task.Root{Path: "/fixture/writer", Device: "1", Inode: "3", GitCommonDirectory: "/fixture/project/.git"}, ModelAlias: "selected", Model: "controlled-model", Effort: "high", ConfigDigest: "controlled-config"}}
	f.provider = &controlledProvider{provider: kind, observations: map[task.Reference]client.Observation{}, lostDispatchACK: map[string]bool{}, immediate: map[string]client.Observation{}}
	f.delivery = &controlledDelivery{}
	f.composer = &controlledComposer{provider: kind, blocked: map[string]bool{}}
	f.admission = &controlledAdmission{authority: f.authority}
	f.open()
	t.Cleanup(func() {
		f.fence()
		if f.journal != nil {
			if err := f.journal.Close(); err != nil {
				t.Error(err)
			}
		}
	})
	return f
}

func (f *composition) open() {
	f.t.Helper()
	var err error
	f.journal, err = repo.OpenFilesystem(f.root)
	if err != nil {
		f.t.Fatal(err)
	}
	f.faults = &journalFaults{AdmissionJournal: f.journal}
	f.tasks = &dtoTasks{children: map[string]childRoute{}, followupOperations: map[string]childRoute{}, journal: f.journal}
	for _, step := range f.plan.Steps {
		f.install(step.TaskID, 1)
	}
	f.workflow, err = app.New(f.tasks, f.composer, f.admission, workflowrt.JSONOutputs{})
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *composition) install(taskID string, epoch uint64) {
	f.t.Helper()
	owner, err := repo.New(f.faults, taskID)
	if err != nil {
		f.t.Fatal(err)
	}
	route, err := owner.Select(task.CurrentBinding{OwnerID: "controlled-owner", SessionID: "authority-session", TaskID: taskID, TaskEpoch: epoch, ParticipantID: "controlled-participant", TurnID: "farol-turn"})
	if err != nil {
		f.t.Fatal(err)
	}
	provider := client.Provider(f.provider)
	if f.trace != nil {
		provider = &traceProbeProvider{Provider: provider, journal: f.journal, probe: f.trace}
	}
	service, err := tasksvc.NewOwned(route, f.authority, map[task.Provider]client.Provider{f.authority.binding.Provider: provider}, f.delivery, intent.Fingerprint, providerclient.NewProgress)
	if err != nil {
		f.t.Fatal(err)
	}
	facade, err := control.New(service)
	if err != nil {
		f.t.Fatal(err)
	}
	f.tasks.children[taskID] = childRoute{owner, route, service, facade}
}

func (f *composition) reopen() {
	f.t.Helper()
	f.fence()
	if err := f.journal.Close(); err != nil {
		f.t.Fatal(err)
	}
	f.open()
}

func (f *composition) fence() {
	for _, child := range f.tasks.children {
		child.route.Fence()
	}
	for _, child := range f.tasks.followupOperations {
		child.route.Fence()
	}
}

// The controlled upstream supplies the newer epoch explicitly. Original
// operation reads retain their old route; the same Owner selects the follow-up.
func (f *composition) selectFollowup(taskID, operationID string, epoch uint64) {
	f.t.Helper()
	child := f.tasks.children[taskID]
	b := child.route.Selection()
	b.TaskEpoch, b.TurnID = epoch, "farol-followup"
	route, err := child.owner.Select(b)
	if err != nil {
		f.t.Fatal(err)
	}
	service, err := tasksvc.NewOwned(route, f.authority, map[task.Provider]client.Provider{f.authority.binding.Provider: f.provider}, f.delivery, intent.Fingerprint, providerclient.NewProgress)
	if err != nil {
		f.t.Fatal(err)
	}
	facade, err := control.New(service)
	if err != nil {
		f.t.Fatal(err)
	}
	f.tasks.followupOperations[operationID] = childRoute{child.owner, route, service, facade}
}

func (f *composition) tick(slots int, mode wf.Mode) wf.Report {
	f.t.Helper()
	r, err := tickOf(f.workflow, testContext, f.plan, wf.Budget{Slots: slots, Available: map[wf.Capability]bool{wf.CapabilityCreate: true}}, mode)
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

func progress(t *testing.T, r wf.Report, id string) wf.WorkflowProgress {
	t.Helper()
	for _, row := range r.Steps {
		if row.StepID == id {
			return row
		}
	}
	t.Fatalf("missing step %q in %+v", id, r)
	return wf.WorkflowProgress{}
}

// The helpers below unwrap the operation results into the values the original
// positional rounds returned, so each scenario keeps its original assertions.
func tickOf(s *app.Service, ctx context.Context, p wf.Plan, b wf.Budget, mode wf.Mode) (wf.Report, error) {
	out, err := s.Tick(ctx, app.TickCommand{Plan: p, Budget: b, Mode: mode})
	if out == nil {
		return wf.Report{}, err
	}
	return out.Report, err
}

func cancelOf(s *app.Service, ctx context.Context, p wf.Plan) (wf.Report, error) {
	out, err := s.Cancel(ctx, app.CancelCommand{Plan: p})
	if out == nil {
		return wf.Report{}, err
	}
	return out.Report, err
}

func deliverOf(s *app.Service, ctx context.Context, p wf.Plan) (wf.Report, error) {
	out, err := s.Deliver(ctx, app.DeliverCommand{Plan: p})
	if out == nil {
		return wf.Report{}, err
	}
	return out.Report, err
}

func TestCompositionIndependentThenAggregateAndSeparateParentACK(t *testing.T) {
	p := fixturePlan("a", "b", "c")
	p.Steps[2].Dependencies = []string{"a", "b"}
	f := newComposition(t, p)
	first := f.tick(2, wf.AdmitNew)
	if !reflect.DeepEqual(first.Started, []string{"a", "b"}) || len(f.provider.dispatches) != 2 {
		t.Fatalf("first round: %+v dispatches=%d", first, len(f.provider.dispatches))
	}
	if len(f.delivery.sends) != 0 {
		t.Fatal("dispatch fabricated parent delivery")
	}
	// B finishes first. A's unaccepted output cannot enter the aggregation.
	f.provider.settle("task-b", "create-b", task.Completed, "B")
	second := f.tick(2, wf.AdmitNew)
	if len(second.Started) != 0 || !progress(t, second, "b").Accepted || progress(t, second, "a").Accepted {
		t.Fatalf("out of order result: %+v", second)
	}
	f.provider.settle("task-a", "create-a", task.Completed, "A")
	third := f.tick(2, wf.AdmitNew)
	if !reflect.DeepEqual(third.Started, []string{"c"}) || len(f.provider.dispatches) != 3 || f.provider.dispatches[2].Message != "A+B" {
		t.Fatalf("aggregation: %+v dispatches=%+v", third, f.provider.dispatches)
	}
	if progress(t, third, "a").Delivery != wf.DeliveryPending || len(f.delivery.sends) != 0 {
		t.Fatal("terminal task was treated as delivered")
	}
	f.provider.settle("task-c", "create-c", task.Completed, "A+B")
	fourth := f.tick(2, wf.Reconnect)
	if !progress(t, fourth, "c").Accepted {
		t.Fatalf("aggregation did not settle: %+v", fourth)
	}
	delivered, err := deliverOf(f.workflow, testContext, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.delivery.sends) != 3 {
		t.Fatalf("sends=%+v", f.delivery.sends)
	}
	for _, row := range delivered.Steps {
		if row.Delivery != wf.DeliveryAcknowledged {
			t.Fatalf("delivery state: %+v", delivered)
		}
	}
	for _, send := range f.delivery.sends {
		if send.parent != (task.Parent{ThreadID: p.Parent.ThreadID, TurnID: p.Parent.TurnID}) {
			t.Fatalf("incorrect parent: %+v", send)
		}
	}
	f.reopen()
	reads := f.provider.reads
	for range 3 {
		r := f.tick(2, wf.AdmitNew)
		if len(r.Started) != 0 || !progress(t, r, "c").Accepted {
			t.Fatalf("reconnect: %+v", r)
		}
		if _, err := deliverOf(f.workflow, testContext, p); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.provider.dispatches) != 3 || len(f.delivery.sends) != 3 || f.provider.reads != reads {
		t.Fatal("restored completed work repeated an effect or provider observation")
	}
}

func TestCompositionLostDispatchACKNeverRedispatches(t *testing.T) {
	f := newComposition(t, fixturePlan("a"))
	f.provider.lostDispatchACK["task-a"] = true
	initial := f.tick(1, wf.AdmitNew)
	if progress(t, initial, "a").State != wf.Unknown || len(f.provider.dispatches) != 1 {
		t.Fatalf("lost ACK: %+v", initial)
	}
	// The provider could have completed, but a lost dispatch ACK leaves the
	// original intention pending. Even terminal-looking provider state is no grant.
	f.provider.settle("task-a", "create-a", task.Completed, "A")
	f.reopen()
	for range 3 {
		if r := f.tick(1, wf.AdmitNew); len(r.Started) != 0 || progress(t, r, "a").State != wf.Unknown {
			t.Fatalf("replay after ambiguity: %+v", r)
		}
	}
	if len(f.provider.dispatches) != 1 || f.provider.reads != 0 {
		t.Fatalf("dispatch=%d observation=%d", len(f.provider.dispatches), f.provider.reads)
	}
	snap, err := f.journal.Read(testContext, "task-a")
	if err != nil || snap.Pending != "create-a" {
		t.Fatalf("durable fence: %+v %v", snap, err)
	}
	var active bool
	if err := f.tasks.children["task-a"].route.WithCurrent(testContext, func(b *task.CurrentBinding) error { active = b != nil; return nil }); err != nil || active {
		t.Fatalf("reconstructed owner restored authority: active=%t err=%v", active, err)
	}
}

func TestCompositionCrashAfterDurableIntentBeforeProviderRequest(t *testing.T) {
	f := newComposition(t, fixturePlan("a"))
	f.faults.admit = true
	if r := f.tick(1, wf.AdmitNew); progress(t, r, "a").State != wf.Unknown {
		t.Fatalf("lost admit: %+v", r)
	}
	if len(f.provider.dispatches) != 0 {
		t.Fatal("provider called after lost admission ACK")
	}
	f.reopen()
	for _, mode := range []wf.Mode{wf.Reconnect, wf.AdmitNew} {
		if r := f.tick(1, mode); len(r.Started) != 0 || progress(t, r, "a").State != wf.Unknown {
			t.Fatalf("reconstructed intention: %+v", r)
		}
	}
	if len(f.provider.dispatches) != 0 {
		t.Fatal("reconstruction dispatched pending intent")
	}
	snap, err := f.journal.Read(testContext, "task-a")
	if err != nil || snap.Pending != "create-a" {
		t.Fatalf("pending intention disappeared: %+v %v", snap, err)
	}
}

func TestCompositionLostFinishACKRetainsTerminalAcrossReconstruction(t *testing.T) {
	f := newComposition(t, fixturePlan("a"))
	f.provider.immediate["task-a"] = client.Observation{Lifecycle: task.Completed, Result: "A"}
	f.faults.finish = true
	if r := f.tick(1, wf.AdmitNew); progress(t, r, "a").State != wf.Unknown {
		t.Fatalf("outward finish ACK: %+v", r)
	}
	f.reopen()
	if r := f.tick(1, wf.AdmitNew); !progress(t, r, "a").Accepted || len(r.Started) != 0 {
		t.Fatalf("durable terminal: %+v", r)
	}
	if len(f.provider.dispatches) != 1 || f.provider.reads != 0 {
		t.Fatal("retained terminal replayed provider")
	}
}

func TestCompositionLostObservationACKRetainsOriginalTerminal(t *testing.T) {
	p := fixturePlan("a", "c")
	p.Steps[1].Dependencies = []string{"a"}
	f := newComposition(t, p)
	f.tick(1, wf.AdmitNew)
	f.provider.settle("task-a", "create-a", task.Completed, "A")
	f.faults.observe = true
	if r := f.tick(1, wf.AdmitNew); progress(t, r, "a").State != wf.Unknown || len(r.Started) != 0 {
		t.Fatalf("lost result ACK prematurely aggregated: %+v", r)
	}
	f.reopen()
	if r := f.tick(1, wf.AdmitNew); !progress(t, r, "a").Accepted || !reflect.DeepEqual(r.Started, []string{"c"}) {
		t.Fatalf("retained original result: %+v", r)
	}
	if len(f.provider.dispatches) != 2 || f.provider.dispatches[1].Message != "A" {
		t.Fatalf("wrong aggregate: %+v", f.provider.dispatches)
	}
}

func TestCompositionPartialFailureDoesNotStartDependent(t *testing.T) {
	p := fixturePlan("a", "b", "c")
	p.Steps[2].Dependencies = []string{"a", "b"}
	f := newComposition(t, p)
	f.tick(2, wf.AdmitNew)
	f.provider.settle("task-a", "create-a", task.Failed, "")
	f.provider.settle("task-b", "create-b", task.Completed, "B")
	r := f.tick(2, wf.AdmitNew)
	if progress(t, r, "a").State != wf.Failed || !progress(t, r, "b").Accepted || len(r.Started) != 0 || len(f.provider.dispatches) != 2 {
		t.Fatalf("failure dependency: %+v", r)
	}
}

func TestCompositionBlockedInputAllowsIndependentSibling(t *testing.T) {
	p := fixturePlan("a", "b", "c")
	p.Steps[2].Dependencies = []string{"a"}
	f := newComposition(t, p)
	f.composer.blocked["a"] = true
	r := f.tick(2, wf.AdmitNew)
	if progress(t, r, "a").State != wf.NeedsInput || !reflect.DeepEqual(r.Started, []string{"b"}) || len(f.provider.dispatches) != 1 {
		t.Fatalf("blocked sibling: %+v", r)
	}
	if f.provider.dispatches[0].Intent.TaskID != "task-b" {
		t.Fatal("dependent or blocked step dispatched")
	}
}

func TestCompositionTaskNeedsInputDoesNotOccupySiblingSlot(t *testing.T) {
	p := fixturePlan("a", "b", "c")
	p.Steps[2].Dependencies = []string{"a"}
	f := newComposition(t, p)
	f.provider.immediate["task-a"] = client.Observation{Lifecycle: task.NeedsInput}
	first := f.tick(1, wf.AdmitNew)
	if progress(t, first, "a").State != wf.NeedsInput || !reflect.DeepEqual(first.Started, []string{"a"}) {
		t.Fatalf("Task approval hold: %+v", first)
	}
	second := f.tick(1, wf.AdmitNew)
	if !reflect.DeepEqual(second.Started, []string{"b"}) || len(f.provider.dispatches) != 2 {
		t.Fatalf("approval consumed unrelated capacity: %+v", second)
	}
	if f.provider.dispatches[1].Intent.TaskID != "task-b" {
		t.Fatal("needs-input dependency dispatched")
	}
}

func TestCompositionParentRevokedStopsNewChildrenButRetainsResults(t *testing.T) {
	p := fixturePlan("a", "c")
	p.Steps[1].Dependencies = []string{"a"}
	f := newComposition(t, p)
	f.tick(1, wf.AdmitNew)
	f.provider.settle("task-a", "create-a", task.Completed, "A")
	f.authority.parentClosed = true
	r := f.tick(1, wf.AdmitNew)
	if !progress(t, r, "a").Accepted || progress(t, r, "c").State != wf.Unavailable || len(f.provider.dispatches) != 1 {
		t.Fatalf("revoked parent: %+v", r)
	}
	if _, err := deliverOf(f.workflow, testContext, p); err != nil {
		t.Fatal(err)
	}
	if len(f.delivery.sends) != 0 {
		t.Fatal("revoked parent received delivery")
	}
}

func TestCompositionInvalidDependencyOutputNeverReachesComposer(t *testing.T) {
	for _, tc := range []struct {
		name   string
		output string
		kind   wf.OutputKind
	}{
		{"too-large", strings.Repeat("x", 1025), wf.OutputText},
		{"wrong-type", "plain text", wf.OutputJSON},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := fixturePlan("a", "c")
			p.Steps[0].Output.Kind = tc.kind
			p.Steps[1].Dependencies = []string{"a"}
			f := newComposition(t, p)
			f.tick(1, wf.AdmitNew)
			f.provider.settle("task-a", "create-a", task.Completed, tc.output)
			r := f.tick(1, wf.AdmitNew)
			if progress(t, r, "a").State != wf.InvalidOutput || progress(t, r, "a").Accepted || len(r.Started) != 0 || len(f.provider.dispatches) != 1 {
				t.Fatalf("invalid output aggregation: %+v", r)
			}
			if _, err := deliverOf(f.workflow, testContext, p); err != nil {
				t.Fatal(err)
			}
			if len(f.delivery.sends) != 0 {
				t.Fatal("unaccepted output delivered")
			}
		})
	}
}

func TestCompositionReconnectMissingChildrenCannotLaunch(t *testing.T) {
	f := newComposition(t, fixturePlan("a", "b"))
	r := f.tick(2, wf.Reconnect)
	if len(r.Started) != 0 || len(f.provider.dispatches) != 0 || progress(t, r, "a").State != wf.Unknown || progress(t, r, "b").State != wf.Unknown {
		t.Fatalf("missing-child reconnect: %+v", r)
	}
}

func TestCompositionDocumentedExample(t *testing.T) {
	data, err := os.ReadFile("../../../../../../../docs/agent-workflows/example-plan.json")
	if err != nil {
		t.Fatal(err)
	}
	var p wf.Plan
	if err := json.Unmarshal(data, &p); err != nil {
		t.Fatal(err)
	}
	if err := wf.Validate(p); err != nil {
		t.Fatalf("documented plan invalid: %v", err)
	}
	f := newComposition(t, p)
	if r := f.tick(2, wf.AdmitNew); !reflect.DeepEqual(r.Started, []string{"a", "b"}) {
		t.Fatalf("documented fanout: %+v", r)
	}
	for _, step := range p.Steps {
		if step.ID == "a" || step.ID == "b" {
			f.provider.settle(step.TaskID, step.OperationID, task.Completed, strings.ToUpper(step.ID))
		}
	}
	if r := f.tick(2, wf.AdmitNew); !reflect.DeepEqual(r.Started, []string{"c"}) || len(f.provider.dispatches) != 3 || f.provider.dispatches[2].Message != "A+B" {
		t.Fatalf("documented aggregation: %+v dispatches=%+v", r, f.provider.dispatches)
	}
	for _, step := range p.Steps {
		if step.ID == "c" {
			f.provider.settle(step.TaskID, step.OperationID, task.Completed, "A+B")
		}
	}
	if r := f.tick(2, wf.Reconnect); !progress(t, r, "c").Accepted {
		t.Fatalf("documented aggregate result: %+v", r)
	}
}

func TestCompositionAuditPartialProjectionReopensAcceptedSiblings(t *testing.T) {
	for _, first := range []string{"a", "b"} {
		t.Run(first+"-first", func(t *testing.T) {
			p := fixturePlan("a", "b", "c")
			p.Steps[2].Dependencies = []string{"a", "b"}
			f := newComposition(t, p)
			f.tick(2, wf.AdmitNew)
			output := map[string]string{"a": "A", "b": "B"}
			other := "b"
			if first == "b" {
				other = "a"
			}
			f.provider.settle("task-"+first, "create-"+first, task.Completed, output[first])
			partial := f.tick(2, wf.AdmitNew)
			if !progress(t, partial, first).Accepted || progress(t, partial, other).Accepted || len(partial.Started) != 0 {
				t.Fatalf("partial projection: %+v", partial)
			}
			f.provider.settle("task-"+other, "create-"+other, task.Completed, output[other])
			f.faults.observe = true
			ambiguous := f.tick(2, wf.AdmitNew)
			if !progress(t, ambiguous, first).Accepted || progress(t, ambiguous, other).State != wf.Unknown || len(ambiguous.Started) != 0 {
				t.Fatalf("ambiguous sibling projection: %+v", ambiguous)
			}
			f.reopen()
			reads := f.provider.reads
			recovered := f.tick(2, wf.AdmitNew)
			if !progress(t, recovered, "a").Accepted || !progress(t, recovered, "b").Accepted || !reflect.DeepEqual(recovered.Started, []string{"c"}) {
				t.Fatalf("recovered siblings: %+v", recovered)
			}
			if f.provider.reads != reads || len(f.provider.dispatches) != 3 || f.provider.dispatches[2].Message != "A+B" {
				t.Fatalf("retained outputs replayed or lost: reads=%d/%d dispatches=%+v", reads, f.provider.reads, f.provider.dispatches)
			}
			f.provider.settle("task-c", "create-c", task.Completed, "A+B")
			if !progress(t, f.tick(2, wf.Reconnect), "c").Accepted {
				t.Fatal("aggregation did not settle")
			}
			f.reopen()
			for range 2 {
				if r := f.tick(2, wf.AdmitNew); len(r.Started) != 0 || !progress(t, r, "c").Accepted {
					t.Fatalf("restored aggregation: %+v", r)
				}
			}
			if len(f.provider.dispatches) != 3 {
				t.Fatal("recovered aggregation redispatched")
			}
		})
	}
}

// The fixture's provider has intentionally simple mutable counters. This
// test-local adapter serializes access to those controls while two independent
// actual Task owners retain their terminal observations concurrently. It does
// not prove concurrent workflow admission or a production resource guard.
type auditSynchronizedProvider struct {
	mu               sync.Mutex
	provider         *controlledProvider
	terminalArrivals map[task.Reference]bool
	arrivalCount     int
	allArrived       chan struct{}
}

func (p *auditSynchronizedProvider) Supports(ctx context.Context, b task.Binding) (task.Capabilities, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.provider.Supports(ctx, b)
}

func (p *auditSynchronizedProvider) DispatchObserved(ctx context.Context, d client.Dispatch, progress func(task.Reference) error, event func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.provider.DispatchObserved(ctx, d, progress, event)
}

func (p *auditSynchronizedProvider) Observe(ctx context.Context, b task.Binding, ref task.Reference) (client.Observation, error) {
	// Both selected services must enter observation before either receives its
	// terminal reply. This barrier does not hold the controlled provider lock.
	p.mu.Lock()
	var release <-chan struct{}
	if arrived, expected := p.terminalArrivals[ref]; expected {
		if !arrived {
			p.terminalArrivals[ref] = true
			p.arrivalCount++
			if p.arrivalCount == len(p.terminalArrivals) {
				close(p.allArrived)
			}
		}
		release = p.allArrived
	}
	p.mu.Unlock()
	if release != nil {
		select {
		case <-release:
		case <-ctx.Done():
			return client.Observation{}, ctx.Err()
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.provider.Observe(ctx, b, ref)
}

func TestCompositionAuditConcurrentIndependentResultsAggregateOnce(t *testing.T) {
	p := fixturePlan("a", "b", "c")
	p.Steps[2].Dependencies = []string{"a", "b"}
	f := newComposition(t, p)
	f.tick(2, wf.AdmitNew)
	f.provider.settle("task-a", "create-a", task.Completed, "A")
	f.provider.settle("task-b", "create-b", task.Completed, "B")
	provider := &auditSynchronizedProvider{provider: f.provider, allArrived: make(chan struct{}), terminalArrivals: map[task.Reference]bool{
		{ThreadID: "provider-task-a", TurnID: "create-a"}: false,
		{ThreadID: "provider-task-b", TurnID: "create-b"}: false,
	}}
	for id, child := range f.tasks.children {
		service, err := tasksvc.NewOwned(child.route, f.authority, map[task.Provider]client.Provider{task.Codex: provider}, f.delivery, intent.Fingerprint, providerclient.NewProgress)
		if err != nil {
			t.Fatal(err)
		}
		facade, err := control.New(service)
		if err != nil {
			t.Fatal(err)
		}
		child.service, child.facade = service, facade
		f.tasks.children[id] = child
	}
	type arrival struct {
		taskID string
		result *control.ResultResponse
		err    error
	}
	start := make(chan struct{})
	arrivals := make(chan arrival, 2)
	ctx, cancel := context.WithTimeout(testContext, 3*time.Second)
	defer cancel()
	for _, id := range []string{"task-a", "task-b"} {
		facade := f.tasks.children[id].facade
		go func() {
			<-start
			result, err := facade.Result(ctx, control.TaskRequest{TaskID: id})
			arrivals <- arrival{id, result, err}
		}()
	}
	close(start)
	// Drain both callers before asserting so a failed witness cannot race
	// fixture cleanup against an outstanding selected Task observation.
	results := []arrival{<-arrivals, <-arrivals}
	for _, got := range results {
		if got.err != nil || got.result == nil || !got.result.Retained || got.result.TaskID != got.taskID || got.result.Lifecycle != control.Completed {
			t.Fatalf("concurrent result: %+v", got)
		}
	}
	r := f.tick(2, wf.AdmitNew)
	if !progress(t, r, "a").Accepted || !progress(t, r, "b").Accepted || !reflect.DeepEqual(r.Started, []string{"c"}) || len(f.provider.dispatches) != 3 || f.provider.dispatches[2].Message != "A+B" {
		t.Fatalf("concurrent result aggregation: %+v dispatches=%+v", r, f.provider.dispatches)
	}
	for range 2 {
		if r := f.tick(2, wf.AdmitNew); len(r.Started) != 0 {
			t.Fatalf("aggregate relaunched: %+v", r)
		}
	}
	if len(f.provider.dispatches) != 3 {
		t.Fatal("concurrent terminal arrivals duplicated aggregation")
	}
}

type mutateCompositionRead struct {
	capability.WorkflowTasks
	change func()
}

func (p *mutateCompositionRead) Read(ctx context.Context, taskID, operationID string) (wf.Record, error) {
	if p.change != nil {
		change := p.change
		p.change = nil
		change()
	}
	return p.WorkflowTasks.Read(ctx, taskID, operationID)
}

func TestCompositionCapturedIdentitySurvivesPortYieldAndJournalReopen(t *testing.T) {
	p := fixturePlan("a", "b", "c")
	p.Steps[2].Dependencies = []string{"a", "b"}
	original, err := wf.Capture(p)
	if err != nil {
		t.Fatal(err)
	}
	f := newComposition(t, original)
	available := map[wf.Capability]bool{wf.CapabilityCreate: true}
	ports := &mutateCompositionRead{WorkflowTasks: f.tasks, change: func() {
		p.Steps[0].OperationID = "changed-create"
		p.Steps[1].ID = "changed-step"
		p.Steps[2].Dependencies[0] = "changed-dependency"
		available[wf.CapabilityCreate] = false
	}}
	service, err := app.New(ports, f.composer, f.admission, workflowrt.JSONOutputs{})
	if err != nil {
		t.Fatal(err)
	}
	r, err := tickOf(service, testContext, p, wf.Budget{Slots: 2, Available: available}, wf.AdmitNew)
	if err != nil || !reflect.DeepEqual(r.Started, []string{"a", "b"}) || len(f.provider.dispatches) != 2 || f.provider.dispatches[0].Intent.OperationID != "create-a" {
		t.Fatalf("mutated identity entered actual Task: report=%+v dispatch=%+v err=%v", r, f.provider.dispatches, err)
	}
	f.provider.settle("task-a", "create-a", task.Completed, "A")
	f.provider.settle("task-b", "create-b", task.Completed, "B")
	f.reopen() // Trusted owner supplies the original captured plan, not changed caller data.
	r = f.tick(2, wf.AdmitNew)
	if !reflect.DeepEqual(r.Started, []string{"c"}) || len(f.provider.dispatches) != 3 || f.provider.dispatches[2].Message != "A+B" {
		t.Fatalf("reopen lost captured Task lineage: %+v", r)
	}
}

func TestCompositionCorruptJournalRefusesRestartWithoutRepairOrEffect(t *testing.T) {
	f := newComposition(t, fixturePlan("a"))
	f.tick(1, wf.AdmitNew)
	f.fence()
	if err := f.journal.Close(); err != nil {
		t.Fatal(err)
	}
	f.journal = nil // Already closed; fixture cleanup still fences the old routes.
	path := filepath.Join(f.root.Path, "journal.json")
	// This is the test's private real Task journal, never an installed profile.
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := repo.OpenFilesystem(f.root)
	if store != nil || err == nil {
		t.Fatalf("corrupt snapshot adopted: %v %v", store, err)
	}
	retained, err := os.ReadFile(path)
	if err != nil || string(retained) != "{" || len(f.provider.dispatches) != 1 {
		t.Fatalf("journal repaired or execution replayed: %q %v", retained, err)
	}
	// Fixture cleanup observes the already closed original journal; the failed
	// OpenFilesystem releases its own lease. No workflow owner is reconstructed.
}

// A test-only atomic admission owner serializes reservation + callback and
// retains occupancy on an ambiguous reply. It has no durable implementation,
// background work, or production guard claim. The callback is synchronous.
type traceAtomicAdmission struct {
	mu       sync.Mutex
	parent   wf.Parent
	capacity int
	closed   bool
	occupied map[string]bool
	calls    int
}

func (a *traceAtomicAdmission) Do(ctx context.Context, parent wf.Parent, taskID string, effect func() error) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.closed || parent != a.parent || a.occupied[taskID] || len(a.occupied) >= a.capacity {
		return wf.ErrWorkflowState
	}
	a.occupied[taskID] = true
	a.calls++
	return effect()
}

// Both callers compute the same initially ready root before either may request
// admission. This exposes a stale local-policy decision to the shared owner.
type traceComposerBarrier struct {
	capability.WorkflowComposer
	mu      sync.Mutex
	count   int
	arrived chan struct{}
}

func (c *traceComposerBarrier) Compose(ctx context.Context, step wf.Step, deps map[string]string) (capability.WorkflowSelection, string, error) {
	if step.ID == "a" {
		c.mu.Lock()
		c.count++
		if c.count == 2 {
			close(c.arrived)
		}
		c.mu.Unlock()
		select {
		case <-c.arrived:
		case <-ctx.Done():
			return capability.WorkflowSelection{}, "", ctx.Err()
		}
	}
	return c.WorkflowComposer.Compose(ctx, step, deps)
}

// The original provider records one request and its progress reference, then
// returns a synthetic lost ACK. The gate withholds that reply from Task so
// Reconnect/Cancel can read the actual pending journal while dispatch is live.
type traceReplyGate struct {
	client.Provider
	entered chan struct{}
	release chan struct{}
}

func (p *traceReplyGate) DispatchObserved(ctx context.Context, d client.Dispatch, progress func(task.Reference) error, event func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	r, err := p.Provider.DispatchObserved(ctx, d, progress, event)
	close(p.entered)
	select {
	case <-p.release:
		return r, err
	case <-ctx.Done():
		return task.Receipt{}, ctx.Err()
	}
}

func TestTraceConcurrentAdmissionAndReconnectDuringLostACK(t *testing.T) {
	owner := newTracePlanOwner(t)
	f := newTraceComposition(t, owner)
	f.provider.lostDispatchACK["task-a"] = true
	gate := &traceReplyGate{Provider: f.provider, entered: make(chan struct{}), release: make(chan struct{})}
	for id, child := range f.tasks.children {
		service, err := tasksvc.NewOwned(child.route, f.authority, map[task.Provider]client.Provider{task.Codex: gate}, f.delivery, intent.Fingerprint, providerclient.NewProgress)
		if err != nil {
			t.Fatal(err)
		}
		facade, err := control.New(service)
		if err != nil {
			t.Fatal(err)
		}
		child.service, child.facade = service, facade
		f.tasks.children[id] = child
	}
	admission := &traceAtomicAdmission{parent: f.plan.Parent, capacity: 1, occupied: map[string]bool{}}
	composer := &traceComposerBarrier{WorkflowComposer: f.composer, arrived: make(chan struct{})}
	services := make([]*app.Service, 2)
	for i := range services {
		var err error
		services[i], err = app.New(f.tasks, composer, admission, workflowrt.JSONOutputs{})
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(testContext, 5*time.Second)
	var wg sync.WaitGroup
	var release sync.Once
	unblock := func() { release.Do(func() { close(gate.release) }) }
	defer func() { cancel(); unblock(); wg.Wait() }()
	type outcome struct {
		report wf.Report
		err    error
	}
	results := make(chan outcome, 2)
	for _, service := range services {
		plan := originalTracePlan(t, owner)
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := tickOf(service, ctx, plan, wf.Budget{Slots: 1, Available: map[wf.Capability]bool{wf.CapabilityCreate: true}}, wf.AdmitNew)
			results <- outcome{r, err}
		}()
	}
	select {
	case <-gate.entered:
	case <-ctx.Done():
		t.Fatal("two callers did not reach the controlled dispatch boundary", ctx.Err())
	}
	reader, err := app.New(f.tasks, f.composer, admission, workflowrt.JSONOutputs{})
	if err != nil {
		t.Fatal(err)
	}
	before := assertTraceSafety(t, f, owner)
	r, err := tickOf(reader, ctx, originalTracePlan(t, owner), wf.Budget{Slots: 2, Available: map[wf.Capability]bool{wf.CapabilityCreate: true}}, wf.Reconnect)
	if err != nil || len(r.Started) != 0 || progress(t, r, "a").State != wf.Unknown || progress(t, r, "b").State != wf.Unknown || progress(t, r, "c").State != wf.Unknown {
		t.Fatalf("live lost-ACK reconnect: %+v %v", r, err)
	}
	if _, err := cancelOf(reader, ctx, originalTracePlan(t, owner)); err != nil {
		t.Fatal(err)
	}
	if after := assertTraceSafety(t, f, owner); !reflect.DeepEqual(after, before) {
		t.Fatal("reconnect/cancel changed pending effects", after, before)
	}
	unblock()
	outcomes := []outcome{<-results, <-results}
	wg.Wait()
	for _, result := range outcomes {
		if result.err != nil {
			t.Fatal(result.err)
		}
	}
	if admission.calls != 1 || countTraceEffects(f).provider["create-a"] != 1 || len(f.provider.dispatches) != 1 {
		t.Fatalf("stale callers exceeded global reservation: callbacks=%d effects=%+v", admission.calls, countTraceEffects(f))
	}
	reopenTrace(t, f, owner)
	original, err := f.tasks.Read(testContext, "task-a", "create-a")
	if err != nil || !original.Found || original.State != wf.ReceiptUnknown {
		t.Fatalf("original unknown occupancy was not retained: %+v %v", original, err)
	}
	// A fresh controlled admission owner restores its ONE reservation from the
	// original Task operation, not missing children or a workflow summary.
	restored := &traceAtomicAdmission{parent: f.plan.Parent, capacity: 1, occupied: map[string]bool{"task-a": true}}
	f.workflow, err = app.New(f.tasks, f.composer, restored, workflowrt.JSONOutputs{})
	if err != nil {
		t.Fatal(err)
	}
	before = countTraceEffects(f)
	for _, mode := range []wf.Mode{wf.Reconnect, wf.AdmitNew} {
		if r := f.tick(2, mode); len(r.Started) != 0 || progress(t, r, "a").State != wf.Unknown {
			t.Fatalf("restored occupancy dispatched work: %+v", r)
		}
	}
	if !reflect.DeepEqual(countTraceEffects(f), before) || restored.calls != 0 || f.provider.reads != 0 {
		t.Fatal("unknown execution or missing child restored an effect grant")
	}
	f.authority.parentClosed, restored.closed = true, true
	if r := f.tick(3, wf.AdmitNew); len(r.Started) != 0 || progress(t, r, "a").State != wf.Unknown {
		t.Fatalf("revoked parent erased original fence or admitted work: %+v", r)
	}
	assertTraceSafety(t, f, owner)
}

func TestTraceMissingGlobalReservationCounterexample(t *testing.T) {
	owner := newTracePlanOwner(t)
	f := newTraceComposition(t, owner)
	f.provider.lostDispatchACK["task-a"] = true
	f.tick(1, wf.AdmitNew)
	reopenTrace(t, f, owner)
	// Deliberately omit the global owner. A caller-supplied two-slot policy alone
	// permits B while A is unknown; this is a counterexample to claiming that the
	// existing simple exclusive fixture qualifies a one-slot global resource.
	r := f.tick(2, wf.AdmitNew)
	if !reflect.DeepEqual(r.Started, []string{"b"}) || progress(t, r, "a").State != wf.Unknown || countTraceEffects(f).provider["create-b"] != 1 || countTraceEffects(f).provider["create-c"] != 0 {
		t.Fatalf("negative control did not expose missing global reservation: %+v %+v", r, countTraceEffects(f))
	}
	assertTraceSafety(t, f, owner)
}

// This explicit input port supplies the SAME original plan after each test
// reconstruction. It holds synthetic input in memory, not a new durable store.
// It proves only the consumer of a trusted plan owner; production activation is
// still an external owner seam. No Task progress is copied into this owner.
type tracePlanOwner interface {
	Original(context.Context) (wf.Plan, error)
}

type controlledTracePlanOwner struct{ original wf.Plan }

func (p controlledTracePlanOwner) Original(ctx context.Context) (wf.Plan, error) {
	if err := ctx.Err(); err != nil {
		return wf.Plan{}, err
	}
	return wf.Capture(p.original)
}

func newTracePlanOwner(t *testing.T) tracePlanOwner {
	t.Helper()
	p := fixturePlan("a", "b", "c")
	p.Steps[2].Dependencies = []string{"a", "b"}
	original, err := wf.Capture(p)
	if err != nil {
		t.Fatal(err)
	}
	return controlledTracePlanOwner{original: original}
}

func originalTracePlan(t *testing.T, owner tracePlanOwner) wf.Plan {
	t.Helper()
	p, err := owner.Original(testContext)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func reopenTrace(t *testing.T, f *composition, owner tracePlanOwner) {
	t.Helper()
	p := originalTracePlan(t, owner)
	if !reflect.DeepEqual(p, f.plan) {
		t.Fatal("reconstruction replaced the original immutable plan")
	}
	f.plan = p
	f.reopen()
}

type traceCounts struct {
	provider map[string]int
	parent   map[string]int
}

// The probe observes, never approves or blocks a provider request. Transient
// test evidence is captured at the actual C Dispatch boundary, before returning
// to the workflow; a later settlement cannot repair a premature request witness.
type traceEffectProbe struct {
	mu       sync.Mutex
	requests [][]repoport.Operation
}

type traceProbeProvider struct {
	client.Provider
	journal repoport.Journal
	probe   *traceEffectProbe
}

func (p *traceProbeProvider) DispatchObserved(ctx context.Context, d client.Dispatch, progress func(task.Reference) error, event func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	if d.Intent.OperationID == "create-c" {
		var originals []repoport.Operation
		for _, id := range []string{"create-a", "create-b"} {
			op, err := p.journal.Lookup(ctx, id)
			if err == nil && op != nil {
				originals = append(originals, *op)
			}
		}
		p.probe.mu.Lock()
		p.probe.requests = append(p.probe.requests, originals)
		p.probe.mu.Unlock()
	}
	return p.Provider.DispatchObserved(ctx, d, progress, event)
}

func (p *traceEffectProbe) validRequests() (int, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, originals := range p.requests {
		if len(originals) != 2 {
			return len(p.requests), false
		}
		for i, id := range []string{"a", "b"} {
			op := originals[i]
			if op.Intent.TaskID != "task-"+id || op.Intent.OperationID != "create-"+id || op.Intent.Action != task.Create || op.Intent.Parent != (task.Parent{ThreadID: "parent", TurnID: "parent-turn"}) || !op.Settled || op.Receipt.State != task.Known || op.Receipt.Lifecycle != task.Completed || op.Receipt.Result != strings.ToUpper(id) || op.Receipt.Reference != (task.Reference{ThreadID: "provider-task-" + id, TurnID: "create-" + id}) {
				return len(p.requests), false
			}
		}
	}
	return len(p.requests), true
}

func newTraceComposition(t *testing.T, owner tracePlanOwner) *composition {
	t.Helper()
	f := newComposition(t, originalTracePlan(t, owner))
	f.trace = &traceEffectProbe{}
	for id, child := range f.tasks.children {
		provider := &traceProbeProvider{Provider: f.provider, journal: f.journal, probe: f.trace}
		service, err := tasksvc.NewOwned(child.route, f.authority, map[task.Provider]client.Provider{task.Codex: provider}, f.delivery, intent.Fingerprint, providerclient.NewProgress)
		if err != nil {
			t.Fatal(err)
		}
		facade, err := control.New(service)
		if err != nil {
			t.Fatal(err)
		}
		child.service, child.facade = service, facade
		f.tasks.children[id] = child
	}
	return f
}

// This cut hides the observation BEFORE writing its result. Reopen may poll the
// original positively-known running operation again; it cannot redispatch it.
type traceBeforeResultRecord struct {
	repoport.SelectedJournal
	fired bool
}

func (j *traceBeforeResultRecord) Observe(ctx context.Context, before repoport.Snapshot, next task.Task) error {
	if !j.fired {
		j.fired = true
		return task.ErrUnknown
	}
	return j.SelectedJournal.Observe(ctx, before, next)
}

func cutTraceBeforeResult(t *testing.T, f *composition, taskID string) *traceBeforeResultRecord {
	t.Helper()
	child := f.tasks.children[taskID]
	cut := &traceBeforeResultRecord{SelectedJournal: child.route}
	provider := &traceProbeProvider{Provider: f.provider, journal: f.journal, probe: f.trace}
	service, err := tasksvc.NewOwned(cut, f.authority, map[task.Provider]client.Provider{task.Codex: provider}, f.delivery, intent.Fingerprint, providerclient.NewProgress)
	if err != nil {
		t.Fatal(err)
	}
	facade, err := control.New(service)
	if err != nil {
		t.Fatal(err)
	}
	child.service, child.facade = service, facade
	f.tasks.children[taskID] = child
	return cut
}

func countTraceEffects(f *composition) traceCounts {
	c := traceCounts{provider: map[string]int{}, parent: map[string]int{}}
	for _, d := range f.provider.dispatches {
		c.provider[d.Intent.OperationID]++
	}
	for _, d := range f.delivery.sends {
		c.parent[d.operationID]++
	}
	return c
}

// The reference invariant compares actual provider/parent IO logs against the
// fixed plan, and the actual retained operations against aggregation admission.
// It is separate from the workflow's Report and uses no guessed missing state.
func assertTraceSafety(t *testing.T, f *composition, owner tracePlanOwner) traceCounts {
	t.Helper()
	p := originalTracePlan(t, owner)
	counts := countTraceEffects(f)
	if f.trace == nil {
		t.Fatal("trace is missing the effect-boundary dependency probe")
	}
	if n, valid := f.trace.validRequests(); !valid || n != counts.provider["create-c"] {
		t.Fatalf("aggregation was requested before original results were retained: witnesses=%d valid=%t effects=%+v", n, valid, counts)
	}
	for _, n := range counts.provider {
		if n > 1 {
			t.Fatalf("provider effect replayed: %+v", counts)
		}
	}
	for _, n := range counts.parent {
		if n > 1 {
			t.Fatalf("parent effect replayed: %+v", counts)
		}
	}
	for _, d := range f.provider.dispatches {
		var step wf.Step
		for _, s := range p.Steps {
			if s.TaskID == d.Intent.TaskID {
				step = s
			}
		}
		if step.ID == "" || (d.Intent.Action != task.Create && d.Intent.Action != task.Cancel) || d.Intent.Parent != (task.Parent{ThreadID: p.Parent.ThreadID, TurnID: p.Parent.TurnID}) ||
			(d.Intent.Action == task.Create && d.Intent.OperationID != step.OperationID) ||
			(d.Intent.Action == task.Cancel && (d.Intent.OperationID != step.CancelOperationID || d.Intent.Expected != (task.Reference{ThreadID: "provider-" + step.TaskID, TurnID: step.OperationID}))) {
			t.Fatalf("effect escaped original identity/parent: %+v", d)
		}
		if step.ID == "c" && d.Intent.Action == task.Create {
			for _, dependency := range p.Steps[:2] {
				op, err := f.journal.Lookup(testContext, dependency.OperationID)
				if err != nil || op == nil || !op.Settled || op.Receipt.State != task.Known || op.Receipt.Lifecycle != task.Completed || op.Receipt.Result != strings.ToUpper(dependency.ID) {
					t.Fatalf("aggregation consumed unacknowledged original result: %+v %v", op, err)
				}
			}
			if d.Message != "A+B" {
				t.Fatalf("aggregation consumed different outputs: %q", d.Message)
			}
		}
	}
	for _, send := range f.delivery.sends {
		var step wf.Step
		for _, s := range p.Steps {
			if s.DeliveryOperationID == send.operationID {
				step = s
			}
		}
		if step.ID == "" || send.parent != (task.Parent{ThreadID: p.Parent.ThreadID, TurnID: p.Parent.TurnID}) || send.reference != (task.Reference{ThreadID: "provider-" + step.TaskID, TurnID: step.OperationID}) {
			t.Fatalf("delivery escaped original identity/parent: %+v", send)
		}
	}
	return counts
}

func TestTraceLateCompletionCannotRepairPrematureRequestWitness(t *testing.T) {
	owner := newTracePlanOwner(t)
	f := newTraceComposition(t, owner)
	selection := capability.WorkflowSelection{Provider: "codex", ProjectID: "project", WorkspaceID: "writer", ModelAlias: "selected", Effort: "high"}
	// Deliberately bypass workflow policy through the actual Task DTO consumer.
	// Task does not own this DAG: this is a bad scheduling counterexample for
	// the transient oracle, not a consumer defect or a shipping integration.
	if _, err := f.tasks.Create(testContext, capability.WorkflowLaunch{TaskID: "task-c", OperationID: "create-c", Message: "A+B", Selection: selection, Parent: f.plan.Parent}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		output := "A"
		if id == "b" {
			output = "B"
		}
		f.provider.immediate["task-"+id] = client.Observation{Lifecycle: task.Completed, Result: output}
		if _, err := f.tasks.Create(testContext, capability.WorkflowLaunch{TaskID: "task-" + id, OperationID: "create-" + id, Message: output, Selection: selection, Parent: f.plan.Parent}); err != nil {
			t.Fatal(err)
		}
		op, err := f.journal.Lookup(testContext, "create-"+id)
		if err != nil || op == nil || !op.Settled || op.Receipt.State != task.Known || op.Receipt.Lifecycle != task.Completed {
			t.Fatalf("counterexample's later completion absent: %+v %v", op, err)
		}
	}
	if n, valid := f.trace.validRequests(); n != 1 || valid || countTraceEffects(f).provider["create-c"] != 1 {
		t.Fatalf("oracle accepted later completion as prior admission: requests=%d valid=%t effects=%+v", n, valid, countTraceEffects(f))
	}
}

// The finite trace matrix combines actual Task persistence boundaries with an
// already settled sibling and later parent withdrawal. It uses only controlled
// ports and the explicit original-plan input; there is no durable workflow store
// or production admission/atomic-control qualification in these witnesses.
func TestTraceRestartBoundaryCombinations(t *testing.T) {
	boundaries := []string{"admitACK", "requestACK", "finishACK", "resultObserveACK", "beforeResultRecord", "parentSendACK", "deliveryFinishACK"}
	for _, boundary := range boundaries {
		for _, first := range []string{"a", "b"} {
			for _, revoked := range []bool{false, true} {
				parent := "open"
				if revoked {
					parent = "revoked"
				}
				t.Run(boundary+"/"+first+"-first/"+parent, func(t *testing.T) {
					owner := newTracePlanOwner(t)
					f, second := traceSettledSibling(t, owner, first)
					taskID, createID := "task-"+second, "create-"+second
					switch boundary {
					case "admitACK":
						f.faults.admit = true
					case "requestACK":
						f.provider.lostDispatchACK[taskID] = true
					case "finishACK":
						f.provider.immediate[taskID] = client.Observation{Lifecycle: task.Completed, Result: strings.ToUpper(second)}
						f.faults.finish = true
					}
					launched := f.tick(1, wf.AdmitNew)
					if !reflect.DeepEqual(launched.Started, []string{second}) {
						t.Fatalf("second boundary launch: %+v", launched)
					}
					assertTraceSafety(t, f, owner)
					if boundary == "resultObserveACK" || boundary == "beforeResultRecord" || boundary == "parentSendACK" || boundary == "deliveryFinishACK" {
						f.provider.settle(taskID, createID, task.Completed, strings.ToUpper(second))
						if boundary == "resultObserveACK" {
							f.faults.observe = true
						}
						var cut *traceBeforeResultRecord
						if boundary == "beforeResultRecord" {
							cut = cutTraceBeforeResult(t, f, taskID)
						}
						observed := f.tick(1, wf.Reconnect)
						if cut != nil && !cut.fired {
							t.Fatal("before-result record cut was not exercised")
						}
						if boundary == "resultObserveACK" || boundary == "beforeResultRecord" {
							if progress(t, observed, second).State != wf.Unknown {
								t.Fatalf("lost observation ACK: %+v", observed)
							}
						} else if !progress(t, observed, second).Accepted {
							t.Fatalf("second settlement: %+v", observed)
						}
						if boundary == "parentSendACK" || boundary == "deliveryFinishACK" {
							if boundary == "parentSendACK" {
								f.delivery.lostACK = true
							} else {
								f.faults.finish = true
							}
							delivered, err := deliverOf(f.workflow, testContext, f.plan)
							if err != nil {
								t.Fatal(err)
							}
							want := wf.DeliveryAcknowledged
							if boundary == "parentSendACK" {
								want = wf.DeliveryUnknown
							}
							if progress(t, delivered, second).Delivery != want {
								t.Fatalf("delivery boundary: %+v", delivered)
							}
							f.delivery.lostACK = false // Retained unknown operation still forbids another Send.
						}
					}
					assertTraceSafety(t, f, owner)
					f.authority.parentClosed = revoked
					reopenTrace(t, f, owner)
					beforeReconnect := assertTraceSafety(t, f, owner)
					reconnected := f.tick(1, wf.Reconnect)
					if len(reconnected.Started) != 0 || progress(t, reconnected, "c").State != wf.Unknown || !progress(t, reconnected, first).Accepted {
						t.Fatalf("reconnect changed retained sibling or launched missing child: %+v", reconnected)
					}
					if after := assertTraceSafety(t, f, owner); !reflect.DeepEqual(beforeReconnect, after) {
						t.Fatalf("reconnect emitted effect: before=%+v after=%+v", beforeReconnect, after)
					}
					unknownExecution := boundary == "admitACK" || boundary == "requestACK"
					if unknownExecution {
						if progress(t, reconnected, second).State != wf.Unknown {
							t.Fatalf("unknown execution was reauthorized: %+v", reconnected)
						}
						pending, err := f.journal.Read(testContext, taskID)
						if err != nil || pending.Pending != createID {
							t.Fatalf("original create fence lost: %+v %v", pending, err)
						}
					} else if !progress(t, reconnected, second).Accepted {
						t.Fatalf("retained second completion lost: %+v", reconnected)
					}
					admitted := f.tick(1, wf.AdmitNew)
					canAggregate := !unknownExecution && !revoked
					if canAggregate {
						if !reflect.DeepEqual(admitted.Started, []string{"c"}) {
							t.Fatalf("known retained dependencies did not aggregate: %+v", admitted)
						}
						f.provider.settle("task-c", "create-c", task.Completed, "A+B")
						if !progress(t, f.tick(1, wf.Reconnect), "c").Accepted {
							t.Fatal("aggregation result not retained")
						}
					} else if len(admitted.Started) != 0 {
						t.Fatalf("unknown execution/closed parent launched child: %+v", admitted)
					}
					if _, err := deliverOf(f.workflow, testContext, f.plan); err != nil {
						t.Fatal(err)
					}
					counts := assertTraceSafety(t, f, owner)
					wantSecond := 1
					if boundary == "admitACK" {
						wantSecond = 0
					}
					wantAggregate := 0
					if canAggregate {
						wantAggregate = 1
					}
					if counts.provider["create-"+first] != 1 || counts.parent["deliver-"+first] != 1 || counts.provider[createID] != wantSecond || counts.provider["create-c"] != wantAggregate {
						t.Fatalf("unexpected trace effects: %+v", counts)
					}
					if boundary == "parentSendACK" {
						pending, err := f.journal.Read(testContext, taskID)
						if err != nil || pending.Pending != "deliver-"+second || counts.parent["deliver-"+second] != 1 {
							t.Fatalf("unknown delivery fence/resend: %+v counts=%+v err=%v", pending, counts, err)
						}
					}
					reopenTrace(t, f, owner)
					f.tick(1, wf.Reconnect)
					f.tick(1, wf.AdmitNew)
					if _, err := deliverOf(f.workflow, testContext, f.plan); err != nil {
						t.Fatal(err)
					}
					if after := assertTraceSafety(t, f, owner); !reflect.DeepEqual(counts, after) {
						t.Fatalf("settled reconstruction repeated effect: before=%+v after=%+v", counts, after)
					}
				})
			}
		}
	}
}

func TestTickOperationReturnsReportResultAndNoResultForInvalidPlan(t *testing.T) {
	f := newComposition(t, fixturePlan("a"))
	out, err := f.workflow.Tick(testContext, app.TickCommand{Plan: f.plan, Budget: wf.Budget{Slots: 1}, Mode: wf.Reconnect})
	if err != nil || out == nil || out.Report.WorkflowID != f.plan.ID || len(out.Report.Steps) != 1 || len(out.Report.Started) != 0 {
		t.Fatalf("Tick result: %+v, %v", out, err)
	}
	for name, command := range map[string]app.TickCommand{
		"empty plan": {Budget: wf.Budget{Slots: 1}, Mode: wf.Reconnect},
		"mode":       {Plan: f.plan, Budget: wf.Budget{Slots: 1}, Mode: 9},
		"slots":      {Plan: f.plan, Budget: wf.Budget{Slots: -1}, Mode: wf.AdmitNew},
	} {
		if out, err := f.workflow.Tick(testContext, command); out != nil || !errors.Is(err, wf.ErrWorkflowInvalid) {
			t.Fatalf("%s: %+v, %v", name, out, err)
		}
	}
}

func TestCompositionExplicitContinueUsesNewSelectedEpochAndRetainsOriginal(t *testing.T) {
	f := newComposition(t, fixturePlan("a"))
	f.tick(1, wf.AdmitNew)
	request := wf.Followup{TaskID: "task-a", OperationID: "continue-a", ExpectedDispatchID: "create-a", Message: "explicit continuation"}
	f.provider.settle("task-a", "create-a", task.Completed, "A")
	f.tick(1, wf.Reconnect)
	if _, err := deliverOf(f.workflow, testContext, f.plan); err != nil {
		t.Fatal(err)
	}
	if r, err := f.tasks.followup(testContext, request); err == nil {
		t.Fatalf("the original route took a follow-up: %+v", r)
	}
	if len(f.provider.dispatches) != 1 {
		t.Fatal("old epoch dispatched followup")
	}
	f.selectFollowup("task-a", "continue-a", 2)
	r, err := f.tasks.followup(testContext, request)
	if err != nil || r.State != wf.ReceiptKnown || r.Action != "continue" || r.OperationID != "continue-a" {
		t.Fatalf("explicit followup: %+v %v", r, err)
	}
	if len(f.provider.dispatches) != 2 || f.provider.dispatches[1].Intent.Expected != (task.Reference{ThreadID: "provider-task-a", TurnID: "create-a"}) || f.provider.dispatches[1].Intent.Admission.TaskEpoch != 2 {
		t.Fatalf("followup identity: %+v", f.provider.dispatches)
	}
	retained, err := f.tasks.Read(testContext, request.TaskID, request.OperationID)
	if err != nil || retained != r {
		t.Fatalf("original followup observation: %+v %v", retained, err)
	}
	if len(f.provider.dispatches) != 2 {
		t.Fatal("reading followup dispatched another effect")
	}
	old, err := f.tasks.Read(testContext, "task-a", "create-a")
	if err != nil || old.Output != "A" || old.Outcome != wf.Completed {
		t.Fatalf("original result overwritten: %+v %v", old, err)
	}
}

func TestCompositionUnknownFollowupReadsOriginalAndNeverRepeatsEffect(t *testing.T) {
	f := newComposition(t, fixturePlan("a"))
	f.tick(1, wf.AdmitNew)
	f.provider.settle("task-a", "create-a", task.Completed, "A")
	f.tick(1, wf.Reconnect)
	if _, err := deliverOf(f.workflow, testContext, f.plan); err != nil {
		t.Fatal(err)
	}
	f.selectFollowup("task-a", "continue-a", 2)
	f.provider.lostDispatchACK["task-a"] = true
	request := wf.Followup{TaskID: "task-a", OperationID: "continue-a", ExpectedDispatchID: "create-a", Message: "explicit continuation"}
	r, err := f.tasks.followup(testContext, request)
	if err != nil || r.State != wf.ReceiptUnknown {
		t.Fatalf("unknown followup: %+v %v", r, err)
	}
	retained, err := f.tasks.Read(testContext, request.TaskID, request.OperationID)
	if err != nil || retained.State != wf.ReceiptUnknown {
		t.Fatalf("unknown retained query: %+v %v", retained, err)
	}
	if len(f.provider.dispatches) != 2 {
		t.Fatal("unknown followup redispatched")
	}
}

func TestCompositionOldDeliveryTargetRefusesCompletedExternalFollowup(t *testing.T) {
	f := newComposition(t, fixturePlan("a"))
	f.tick(1, wf.AdmitNew)
	f.provider.settle("task-a", "create-a", task.Completed, "A")
	f.tick(1, wf.Reconnect)
	// A different authorized caller can change the Task outside this workflow.
	// It uses the actual same Owner with a new selected epoch, without delivering
	// the workflow's original result. This is why adapter exact guards are needed.
	f.selectFollowup("task-a", "external-followup", 2)
	request := wf.Followup{TaskID: "task-a", OperationID: "external-followup", ExpectedDispatchID: "create-a", Message: "external continuation"}
	if _, err := f.tasks.followup(testContext, request); err != nil {
		t.Fatal(err)
	}
	f.provider.settle("task-a", "external-followup", task.Completed, "new result")
	if _, err := f.tasks.followupOperations["external-followup"].facade.Result(testContext, control.TaskRequest{TaskID: "task-a"}); err != nil {
		t.Fatal(err)
	}
	old, err := f.tasks.Read(testContext, "task-a", "create-a")
	if err != nil || old.Output != "A" {
		t.Fatalf("original result: %+v %v", old, err)
	}
	target := capability.WorkflowTarget{TaskID: "task-a", OperationID: "deliver-a", ExpectedDispatchID: "create-a", Reference: old.Reference}
	if _, err := f.tasks.Deliver(testContext, target); !errors.Is(err, wf.ErrWorkflowIdentity) {
		t.Fatalf("old target sent newer result: %v", err)
	}
	if _, err := deliverOf(f.workflow, testContext, f.plan); err != nil {
		t.Fatal(err)
	}
	if len(f.delivery.sends) != 0 {
		t.Fatal("new dispatch delivered under old workflow delivery identity")
	}
}

func TestCompositionFailedResultDeliveryAllowsExplicitSupportedFollowup(t *testing.T) {
	f := newComposition(t, fixturePlan("a"))
	f.tick(1, wf.AdmitNew)
	f.provider.settle("task-a", "create-a", task.Failed, "")
	report := f.tick(1, wf.Reconnect)
	if progress(t, report, "a").Accepted {
		t.Fatal("failed output accepted for dependency")
	}
	delivered, err := deliverOf(f.workflow, testContext, f.plan)
	if err != nil || progress(t, delivered, "a").Delivery != wf.DeliveryAcknowledged {
		t.Fatalf("failure delivery: %+v %v", delivered, err)
	}
	request := wf.Followup{TaskID: "task-a", OperationID: "continue-failed-a", ExpectedDispatchID: "create-a", Message: "synthetic recovery"}
	f.selectFollowup("task-a", request.OperationID, 2)
	r, err := f.tasks.followup(testContext, request)
	if err != nil || r.State != wf.ReceiptKnown || r.Outcome != wf.Running || len(f.provider.dispatches) != 2 {
		t.Fatalf("known failed follow-up: %+v %v", r, err)
	}
}

func TestCompositionExplicitClaudeResumePreservesSessionAndNewInvocation(t *testing.T) {
	f := newCompositionFor(t, fixturePlan("a"), task.Claude)
	f.tick(1, wf.AdmitNew)
	request := wf.Followup{TaskID: "task-a", OperationID: "resume-a", ExpectedDispatchID: "create-a", Message: "synthetic resume", Resume: true}
	f.provider.settle("task-a", "create-a", task.Completed, "A")
	f.tick(1, wf.Reconnect)
	if _, err := deliverOf(f.workflow, testContext, f.plan); err != nil {
		t.Fatal(err)
	}
	f.selectFollowup("task-a", request.OperationID, 2)
	r, err := f.tasks.followup(testContext, request)
	if err != nil || r.State != wf.ReceiptKnown || r.Reference.SessionID != "provider-task-a" || r.Reference.InvocationID != "resume-a" || r.Reference.ThreadID != "" || r.Reference.TurnID != "" {
		t.Fatalf("wrong resumed identity: %+v %v", r, err)
	}
	if len(f.provider.dispatches) != 2 || f.provider.dispatches[1].Intent.Action != task.Resume || f.provider.dispatches[1].Intent.Expected.InvocationID != "create-a" {
		t.Fatal("resume bypassed original Task control")
	}
	observed, err := f.tasks.Read(testContext, request.TaskID, request.OperationID)
	if err != nil || observed != r {
		t.Fatalf("resume observation: %+v %v", observed, err)
	}
}
