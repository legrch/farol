package profile

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
)

// Port doubles only: no filesystem, facade, runtime or Chat registry is
// exercised here. The composed behaviour is covered from composition.

type workflowControl struct {
	label   string
	binding *task.Binding
	err     error
}

type workflowStore struct {
	f    *workflowFixture
	plan wf.Plan
	op   *repo.Operation
	errs map[string]error
}

func (s *workflowStore) Plan(context.Context, string) (wf.Plan, error) {
	s.f.note("plan")
	return s.plan, s.errs["plan"]
}

func (s *workflowStore) Lookup(context.Context, string) (*repo.Operation, error) {
	s.f.note("operation")
	return s.op, s.errs["operation"]
}

type workflowParentPeer struct {
	f     *workflowFixture
	label string
}

func (p *workflowParentPeer) RecheckParent(context.Context, task.Parent) error {
	p.f.note("parent " + p.label)
	if p.f.duringParent != nil {
		p.f.duringParent()
	}
	return p.f.parentErrs[p.label]
}

type workflowComposerFake struct{ capability.WorkflowComposer }

// workflowFixture is a lifetime with two selected Tasks and the collaborators of
// one captured workflow, logging every read in order.
type workflowFixture struct {
	*fixture
	calls   []string
	chat    peer.WorkflowChat
	chatErr error
	store   *workflowStore
	stored  repo.WorkflowStore
	peers   []peer.ProfileParent

	duringParent func()
	duringRound  func()
	parentErrs   map[string]error
	roundErr     error
	runnerErr    error
}

func (f *workflowFixture) note(call string) { f.calls = append(f.calls, call) }

func (f *workflowFixture) Facade(v any) bool { _, ok := v.(*workflowControl); return ok }

func (f *workflowFixture) Resolve(_ context.Context, v any, in capability.WorkflowSelection) (*task.Binding, any, error) {
	c := v.(*workflowControl)
	f.note("resolve " + c.label)
	return c.binding, "answer " + c.label, c.err
}

func (f *workflowFixture) round(call string) (wf.Report, error) {
	f.note(call)
	if f.duringRound != nil {
		f.duringRound()
	}
	return wf.Report{WorkflowID: "workflow"}, f.roundErr
}

func (f *workflowFixture) Activate(context.Context, wf.Plan, wf.Budget) (wf.Report, error) {
	return f.round("activate")
}

func (f *workflowFixture) Reconnect(context.Context, string, wf.Budget) (wf.Report, error) {
	return f.round("reconnect")
}

func (f *workflowFixture) Cancel(context.Context, string) (wf.Report, error) {
	return f.round("cancel")
}

func (f *workflowFixture) Deliver(context.Context, string) (wf.Report, error) {
	return f.round("deliver")
}

func (f *workflowFixture) dependencies() WorkflowDependencies {
	composer := &workflowComposerFake{}
	return WorkflowDependencies{
		Composer: composer,
		Chats: func(handle string) (peer.WorkflowChat, error) {
			f.note("chat")
			if handle != f.chat.ID {
				return peer.WorkflowChat{}, errors.New("unknown handle")
			}
			return f.chat, f.chatErr
		},
		Stores:   func() (repo.WorkflowStore, bool) { f.note("store"); return f.stored, f.stored != nil },
		Controls: f,
		Runners: func(store repo.WorkflowStore, routes capability.WorkflowRoutes, got capability.WorkflowComposer, parents capability.WorkflowParents, capacity int) (capability.WorkflowRunner, error) {
			f.note("runner")
			if store != f.stored || routes == nil || got != composer || parents == nil || capacity < 1 {
				f.t.Error("runner built over something else than the capture", store, capacity)
			}
			return f, f.runnerErr
		},
	}
}

func workflowScope(taskID, turnID string) task.CurrentBinding {
	return task.CurrentBinding{OwnerID: "owner", SessionID: "session", TaskID: taskID, TaskEpoch: 1, ParticipantID: "participant", TurnID: turnID}
}

// choose selects one turn whose control is a labelled double.
func (f *workflowFixture) choose(t *testing.T, scope task.CurrentBinding, chat string) *workflowControl {
	t.Helper()
	turn := f.turn()
	turn.Scope, turn.ChatHandle = scope, chat
	binding := fixtureBinding()
	control := &workflowControl{label: scope.TaskID + "/" + scope.TurnID, binding: &binding}
	command := f.selection(turn)
	command.Build = func(repo.SelectedJournal, clientport.ProfileClient, peer.Authority) (any, error) { return control, nil }
	if _, err := command.Select(context.Background(), SelectCommand{}); err != nil {
		t.Fatal(err)
	}
	return control
}

func newWorkflowFixture(t *testing.T) *workflowFixture {
	t.Helper()
	f := &workflowFixture{fixture: newFixture(t), parentErrs: map[string]error{}}
	f.fixture.chats["other"] = fixtureChat(f.fixture)
	conversation := new(int)
	f.chat = peer.WorkflowChat{ID: "chat", Conversation: conversation, Binding: f.fixture.chats["chat"].Binding}
	f.store = &workflowStore{f: f, errs: map[string]error{}, plan: workflowPlan("first")}
	f.stored = f.store
	return f
}

func workflowPlan(taskID string) wf.Plan {
	return wf.Plan{ID: "workflow", Parent: wf.Parent{ThreadID: "parent", TurnID: "parent-turn"}, Steps: []wf.Step{{ID: "step", TaskID: taskID, OperationID: "create", CancelOperationID: "cancel", DeliveryOperationID: "deliver", Required: []wf.Capability{wf.CapabilityCreate}, Output: wf.Output{Kind: wf.OutputText, MaxBytes: 16}}}}
}

func (f *workflowFixture) captureCommand(scopes ...task.CurrentBinding) CaptureCommand {
	return CaptureCommand{Scope: scopes, ChatHandle: "chat", Parent: task.Parent{ThreadID: "parent", TurnID: "parent-turn"}, Capacity: 1}
}

// captured selects "first" and "second" and captures them in the reverse order.
func (f *workflowFixture) captured(t *testing.T) (w *Workflow, first, second *workflowControl) {
	t.Helper()
	first = f.choose(t, workflowScope("first", "turn"), "chat")
	second = f.choose(t, workflowScope("second", "turn"), "chat")
	w, err := CaptureWorkflow(context.Background(), f.service, f.dependencies(), f.captureCommand(workflowScope("second", "turn"), workflowScope("first", "turn")))
	if err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	return w, first, second
}

// labelParents names the parent of each captured turn in selection order.
func (f *workflowFixture) labelParents(t *testing.T, w *Workflow) {
	t.Helper()
	for id, held := range w.turns {
		held.selected.authority.parent = &workflowParentPeer{f: f, label: id}
		record := f.service.tasks[id]
		registered := record.turns[held.scope]
		registered.authority.parent = held.selected.authority.parent
		record.turns[held.scope] = registered
		w.turns[id] = held
	}
}

func TestWorkflowRefusesAReplacedChatTurnOrAssociation(t *testing.T) {
	for name, change := range map[string]func(*workflowFixture){
		"binding":      func(f *workflowFixture) { f.chat.Binding.TurnGeneration++ },
		"conversation": func(f *workflowFixture) { f.chat.Conversation = new(int) },
		"handle":       func(f *workflowFixture) { f.chatErr = errors.New("gone") },
		"control": func(f *workflowFixture) {
			registered := f.service.tasks["first"].turns[workflowScope("first", "turn")]
			registered.control = &workflowControl{}
			f.service.tasks["first"].turns[workflowScope("first", "turn")] = registered
		},
		"turn": func(f *workflowFixture) {
			delete(f.service.tasks["second"].turns, workflowScope("second", "turn"))
		},
		"parent": func(f *workflowFixture) { f.service.tasks["second"].parent.TurnID = "later" },
		"task":   func(f *workflowFixture) { delete(f.service.tasks, "first") },
	} {
		f := newWorkflowFixture(t)
		w, _, _ := f.captured(t)
		change(f)
		if _, err := w.Selected(context.Background(), "first"); err != wf.ErrWorkflowIdentity {
			t.Fatal(name, err)
		}
	}
}

func checkRound(t *testing.T, name string, round func(*Workflow) (bool, wf.Report, error)) {
	t.Helper()
	f := newWorkflowFixture(t)
	w, _, _ := f.captured(t)
	// The engine's error keeps its report.
	f.roundErr = errors.New("engine refused")
	if ok, report, err := round(w); !ok || report.WorkflowID != "workflow" || err != f.roundErr {
		t.Fatal(ok, report, err)
	}
	want := []string{"chat", "store", name, "chat", "store"}
	if name != "activate" {
		want = []string{"chat", "store", "plan", "chat", "store", name, "chat", "store"}
	}
	if !slices.Equal(f.calls, want) {
		t.Fatal("order", f.calls)
	}
	// A withdrawal during the round outranks what the engine answered.
	f.duringRound = func() { f.chat.Binding.TurnGeneration++ }
	if ok, _, err := round(w); ok || err != wf.ErrWorkflowIdentity {
		t.Fatal("engine answer outlived the turn", ok, err)
	}
	f.calls, f.duringRound = nil, nil
	if ok, _, err := round(w); ok || err != wf.ErrWorkflowIdentity || slices.Contains(f.calls, name) || slices.Contains(f.calls, "plan") {
		t.Fatal("round started over a replaced turn", ok, err, f.calls)
	}
}

func TestWorkflowAdmitsOnlyPlansOverItsOwnTasksAndParent(t *testing.T) {
	ctx := context.Background()
	f := newWorkflowFixture(t)
	w, _, _ := f.captured(t)
	foreign := workflowPlan("first")
	foreign.Parent.TurnID = "another"
	for name, c := range map[string]struct {
		plan wf.Plan
		want error
	}{
		"invalid": {wf.Plan{}, wf.ErrWorkflowInvalid},
		"parent":  {foreign, wf.ErrWorkflowIdentity},
		"task":    {workflowPlan("absent"), wf.ErrWorkflowIdentity},
	} {
		if out, err := w.Activate(ctx, ActivateCommand{Plan: c.plan}); out != nil || err != c.want {
			t.Fatal(name, out, err)
		}
		f.store.plan = c.plan
		if out, err := w.Cancel(ctx, CancelCommand{WorkflowID: "workflow"}); out != nil || err != c.want {
			t.Fatal(name, out, err)
		}
	}
	missing := errors.New("no plan")
	f.store.errs["plan"] = missing
	if out, err := w.Deliver(ctx, DeliverCommand{WorkflowID: "workflow"}); out != nil || err != missing {
		t.Fatal(out, err)
	}
	if slices.Contains(f.calls, "activate") || slices.Contains(f.calls, "cancel") || slices.Contains(f.calls, "deliver") {
		t.Fatal("refused plan reached the runner", f.calls)
	}
}

func TestWorkflowRecheckAsksEachDistinctParentOnceInCaptureOrder(t *testing.T) {
	ctx := context.Background()
	parent := wf.Parent{ThreadID: "parent", TurnID: "parent-turn"}
	f := newWorkflowFixture(t)
	w, _, _ := f.captured(t)
	f.labelParents(t, w)
	if err := w.Recheck(ctx, parent); err != nil {
		t.Fatal(err)
	}
	if want := []string{"chat", "store", "parent second", "parent first", "chat", "store"}; !slices.Equal(f.calls, want) {
		t.Fatal("order", f.calls)
	}
	f.calls = nil
	if err := w.Recheck(ctx, wf.Parent{ThreadID: "parent", TurnID: "another"}); err != wf.ErrWorkflowIdentity || slices.Contains(f.calls, "parent second") {
		t.Fatal("foreign parent reached a peer", err, f.calls)
	}
	broken := errors.New("parent gone")
	f.parentErrs["second"], f.calls = broken, nil
	if err := w.Recheck(ctx, parent); err != broken || slices.Contains(f.calls, "parent first") {
		t.Fatal(err, f.calls)
	}
	delete(f.parentErrs, "second")
	f.duringParent = func() { f.chat.Binding.TurnGeneration++ }
	if err := w.Recheck(ctx, parent); err != wf.ErrWorkflowIdentity {
		t.Fatal("turn replaced during the parent reads was accepted", err)
	}

	f = newWorkflowFixture(t)
	w, _, _ = f.captured(t)
	f.labelParents(t, w)
	shared := w.turns["second"].selected.authority.parent
	held := w.turns["first"]
	held.selected.authority.parent = shared
	w.turns["first"] = held
	record := f.service.tasks["first"]
	registered := record.turns[held.scope]
	registered.authority.parent = shared
	record.turns[held.scope] = registered
	if err := w.Recheck(ctx, parent); err != nil {
		t.Fatal(err)
	}
	if want := []string{"chat", "store", "parent second", "chat", "store"}; !slices.Equal(f.calls, want) {
		t.Fatal("shared parent asked twice", f.calls)
	}
}

func TestWorkflowOriginalUsesTheControlOfTheIssuingTurn(t *testing.T) {
	ctx := context.Background()
	f := newWorkflowFixture(t)
	earlier := f.choose(t, workflowScope("first", "turn"), "chat")
	f.choose(t, workflowScope("first", "foreign"), "other")
	current := f.choose(t, workflowScope("first", "current"), "chat")
	w, err := CaptureWorkflow(ctx, f.service, f.dependencies(), f.captureCommand(workflowScope("first", "current")))
	if err != nil {
		t.Fatal(err)
	}
	// Selected after the capture, so it is never adopted.
	f.choose(t, workflowScope("first", "later"), "chat")
	if got, err := w.Selected(ctx, "first"); err != nil || got != any(current) {
		t.Fatal(got, err)
	}
	issued := func(turnID string) *repo.Operation {
		s := workflowScope("first", turnID)
		return &repo.Operation{Intent: task.Intent{TaskID: "first", Binding: fixtureBinding(), Parent: task.Parent{ThreadID: "parent", TurnID: "parent-turn"},
			Admission: task.AdmissionBinding{OwnerID: s.OwnerID, SessionID: s.SessionID, TaskID: s.TaskID, TaskEpoch: s.TaskEpoch, ParticipantID: s.ParticipantID, TurnID: s.TurnID}}}
	}
	for name, c := range map[string]struct {
		op   *repo.Operation
		want any
	}{"absent": {nil, current}, "earlier": {issued("turn"), earlier}, "current": {issued("current"), current}} {
		f.store.op, f.calls = c.op, nil
		got, err := w.Original(ctx, "first", "operation")
		if err != nil || got != c.want {
			t.Fatal(name, got, err)
		}
		if want := []string{"chat", "store", "operation", "chat", "store"}; !slices.Equal(f.calls, want) {
			t.Fatal(name, "order", f.calls)
		}
	}
	for name, change := range map[string]func(*repo.Operation){
		"task":    func(op *repo.Operation) { op.Intent.TaskID = "another" },
		"binding": func(op *repo.Operation) { op.Intent.Binding.HostID = "another" },
		"parent":  func(op *repo.Operation) { op.Intent.Parent.TurnID = "another" },
	} {
		f.store.op = issued("current")
		change(f.store.op)
		if got, err := w.Original(ctx, "first", "operation"); got != nil || err != wf.ErrWorkflowIdentity {
			t.Fatal(name, got, err)
		}
	}
	for _, turnID := range []string{"foreign", "later"} {
		f.store.op = issued(turnID)
		if got, err := w.Original(ctx, "first", "operation"); got != nil || err != wf.ErrWorkflowIdentity {
			t.Fatal(turnID, "turn's control was adopted", got, err)
		}
	}
	f.store.op, f.store.errs["operation"] = nil, errors.New("disk")
	if got, err := w.Original(ctx, "first", "operation"); got != nil || err != wf.ErrWorkflowUnknown {
		t.Fatal(got, err)
	}
	for _, read := range []func() (any, error){
		func() (any, error) { return w.Original(ctx, "absent", "operation") },
		func() (any, error) { return w.Selected(ctx, "absent") },
	} {
		if got, err := read(); got != nil || err != wf.ErrWorkflowIdentity {
			t.Fatal(got, err)
		}
	}
}

func TestWorkflowResolveRefusesAmbiguousAndForeignAnswers(t *testing.T) {
	ctx := context.Background()
	b := fixtureBinding()
	selection := capability.WorkflowSelection{Provider: string(b.Provider), ProjectID: b.ProjectID, WorkspaceID: b.WorkspaceID, ModelAlias: b.ModelAlias, Effort: b.Effort}
	f := newWorkflowFixture(t)
	w, first, second := f.captured(t)
	// Equal bindings: the last capture answers, which is "first" here.
	if got, err := w.Resolve(ctx, selection); err != nil || got != "answer first/turn" {
		t.Fatal(got, err)
	}
	if want := []string{"chat", "store", "resolve first/turn", "chat", "store"}; !slices.Equal(f.calls, want) {
		t.Fatal("order", f.calls)
	}
	other := b
	other.ConfigDigest = "another"
	first.binding = &other
	if got, err := w.Resolve(ctx, selection); got != nil || err != wf.ErrWorkflowIdentity {
		t.Fatal("foreign binding answered", got, err)
	}
	first.binding = nil
	if got, err := w.Resolve(ctx, selection); got != nil || err != wf.ErrWorkflowIdentity {
		t.Fatal("absent answer accepted", got, err)
	}
	broken := errors.New("facade")
	first.binding, first.err = &b, broken
	if got, err := w.Resolve(ctx, selection); got != nil || err != broken {
		t.Fatal(got, err)
	}
	for name, change := range map[string]func(*capability.WorkflowSelection){
		"provider":  func(s *capability.WorkflowSelection) { s.Provider = "claude" },
		"project":   func(s *capability.WorkflowSelection) { s.ProjectID = "another" },
		"workspace": func(s *capability.WorkflowSelection) { s.WorkspaceID = "another" },
		"alias":     func(s *capability.WorkflowSelection) { s.ModelAlias = "another" },
		"effort":    func(s *capability.WorkflowSelection) { s.Effort = "low" },
	} {
		in := selection
		change(&in)
		f.calls = nil
		if got, err := w.Resolve(ctx, in); got != nil || err != wf.ErrWorkflowIdentity || len(f.calls) != 2 {
			t.Fatal(name, got, err, f.calls)
		}
	}
	// Different captured bindings for one selection are refused unasked.
	held := w.turns["second"]
	held.binding = other
	w.turns["second"] = held
	f.service.tasks["second"].selection = fixtureSelection{binding: other, follows: true}
	second.binding, f.calls = &other, nil
	if got, err := w.Resolve(ctx, selection); got != nil || err != wf.ErrWorkflowIdentity || len(f.calls) != 2 {
		t.Fatal("ambiguous selection was resolved", got, err, f.calls)
	}
}
