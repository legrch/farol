//go:build darwin || linux

package task_test

// Actual TaskProfile + original Chat admission + concrete same Task Filesystem
// + Codex facade/client are composed here. Native root qualification, selected
// account/host, net.Pipe RPC and parent delivery remain controlled fixture IO.
// This is not public OpenTaskProfile, shipping wire or live-provider acceptance.
import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	taskchild "github.com/legrch/farol/apps/engine/modules/task/infra/child"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	parentpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/parent"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	workflowrt "github.com/legrch/farol/apps/engine/modules/task/infra/workflow"
)

// WorkflowProfile drives the captured workflow with plain arguments, so the
// composed tests read as one plan and one report per round.
type WorkflowProfile struct{ *profile.Workflow }

func (p *TaskProfile) captureWorkflow(ctx context.Context, composer capability.WorkflowComposer, in profile.CaptureCommand) (*WorkflowProfile, error) {
	w, err := p.NewWorkflow(ctx, composer, in)
	if err != nil {
		return nil, err
	}
	return &WorkflowProfile{w}, nil
}

func (w *WorkflowProfile) Activate(ctx context.Context, plan wf.Plan, budget wf.Budget) (wf.Report, error) {
	out, err := w.Workflow.Activate(ctx, profile.ActivateCommand{Plan: plan, Budget: budget})
	if out == nil {
		return wf.Report{}, err
	}
	return out.Report, err
}

func (w *WorkflowProfile) Reconnect(ctx context.Context, id string, budget wf.Budget) (wf.Report, error) {
	out, err := w.Workflow.Reconnect(ctx, profile.ReconnectCommand{WorkflowID: id, Budget: budget})
	if out == nil {
		return wf.Report{}, err
	}
	return out.Report, err
}

func (w *WorkflowProfile) Cancel(ctx context.Context, id string) (wf.Report, error) {
	out, err := w.Workflow.Cancel(ctx, profile.CancelCommand{WorkflowID: id})
	if out == nil {
		return wf.Report{}, err
	}
	return out.Report, err
}

func (w *WorkflowProfile) Deliver(ctx context.Context, id string) (wf.Report, error) {
	out, err := w.Workflow.Deliver(ctx, profile.DeliverCommand{WorkflowID: id})
	if out == nil {
		return wf.Report{}, err
	}
	return out.Report, err
}

type workflowProfileParent struct{ workflow *WorkflowProfile }

func (a workflowProfileParent) Recheck(ctx context.Context, requested wf.Parent) error {
	return a.workflow.Workflow.Recheck(ctx, requested)
}

type workflowProfileRoutes struct{ workflow *WorkflowProfile }

func (r workflowProfileRoutes) Selected(ctx context.Context, id string) (*controlct.Contract, error) {
	out, err := r.workflow.Workflow.Selected(ctx, id)
	control, _ := out.(*controlct.Contract)
	return control, err
}

func (r workflowProfileRoutes) Original(ctx context.Context, id, operation string) (*controlct.Contract, error) {
	out, err := r.workflow.Workflow.Original(ctx, id, operation)
	control, _ := out.(*controlct.Contract)
	return control, err
}

func (r workflowProfileRoutes) Resolve(ctx context.Context, in capability.WorkflowSelection) (*controlct.ResolveResponse, error) {
	out, err := r.workflow.Workflow.Resolve(ctx, in)
	answer, _ := out.(*controlct.ResolveResponse)
	return answer, err
}

type workflowProfileComposer struct {
	selection capability.WorkflowSelection
	before    func()
}

func (c *workflowProfileComposer) Compose(context.Context, wf.Step, map[string]string) (capability.WorkflowSelection, string, error) {
	if c.before != nil {
		c.before()
	}
	return c.selection, "controlled finite child", nil
}

type workflowProfileDelivery struct {
	calls  atomic.Int32
	before func()
}

func (d *workflowProfileDelivery) Send(_ context.Context, p task.Parent, operationID string, ref task.Reference, result string) (task.Receipt, error) {
	if p != (task.Parent{ThreadID: "parent", TurnID: "parent-turn"}) || operationID != "workflow-deliver" || result != "retained turn-1" {
		return task.Receipt{}, task.ErrIdentity
	}
	if d.before != nil {
		d.before()
	}
	d.calls.Add(1)
	return task.Receipt{State: task.Known, Reference: ref}, nil
}

type workflowProfileFixture struct {
	*taskProfileTestFixture
	store    *taskrepo.Filesystem
	root     taskrepo.FilesystemRoot
	composer *workflowProfileComposer
	delivery *workflowProfileDelivery
	selected *TaskIngress
	// chosen is the turn that selected was chosen for.
	chosen   task.CurrentBinding
	workflow *WorkflowProfile
}

func workflowProfileSetup(t *testing.T, lost bool, epoch uint64) *workflowProfileFixture {
	t.Helper()
	f := taskProfileTestSetup(t, lost)
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	var st unix.Stat_t
	if err = unix.Lstat(path, &st); err != nil {
		t.Fatal(err)
	}
	root := taskrepo.FilesystemRoot{ProfileID: f.profile.peer.ProfileId, Path: path, Device: uint64(st.Dev), Inode: uint64(st.Ino)}
	store, err := taskrepo.OpenFilesystem(root)
	if err != nil {
		t.Fatal(err)
	}
	f.profile.journal.Journal = store
	f.profile.journal.Retire = func() error { f.closed.Add(1); return store.Close() }
	delivery := &workflowProfileDelivery{}
	f.input.Delivery = delivery
	selected := f.selectTurn(t, epoch)
	b := f.input.Selection.Binding
	composer := &workflowProfileComposer{selection: capability.WorkflowSelection{Provider: string(b.Provider), ProjectID: b.ProjectID, WorkspaceID: b.WorkspaceID, ModelAlias: b.ModelAlias, Effort: b.Effort}}
	x := &workflowProfileFixture{taskProfileTestFixture: f, store: store, root: root, composer: composer, delivery: delivery, selected: selected, chosen: f.scope(epoch)}
	x.workflow, err = f.profile.captureWorkflow(context.Background(), x.composer, x.inputForWorkflow())
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func (f *workflowProfileFixture) inputForWorkflow() profile.CaptureCommand {
	b := f.chosen
	return profile.CaptureCommand{Scope: []task.CurrentBinding{{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID}}, ChatHandle: f.input.ChatHandle, Parent: task.Parent(f.input.Parent), Capacity: 1}
}

func workflowProfilePlan() wf.Plan {
	return wf.Plan{ID: "workflow", Parent: wf.Parent{ThreadID: "parent", TurnID: "parent-turn"}, Steps: []wf.Step{{ID: "step", TaskID: "task", OperationID: "workflow-create", CancelOperationID: "workflow-cancel", DeliveryOperationID: "workflow-deliver", Required: []wf.Capability{wf.CapabilityCreate}, Output: wf.Output{Kind: wf.OutputText, MaxBytes: 4096}}}}
}

func workflowProfileBudget() wf.Budget {
	return wf.Budget{Slots: 1, Available: map[wf.Capability]bool{wf.CapabilityCreate: true}}
}

func TestWorkflowProfileOriginalOwnerJournalAndIndependentDelivery(t *testing.T) {
	f := workflowProfileSetup(t, false, 1)
	ctx := context.Background()
	routes := workflowProfileRoutes{f.workflow}
	original, err := routes.Original(ctx, "task", "workflow-create")
	if err != nil || original != f.selected.Control() {
		t.Fatal("original facade replaced", original, err)
	}
	selected, err := routes.Selected(ctx, "task")
	if err != nil || selected != original {
		t.Fatal("selected facade replaced", selected, err)
	}
	if held, _ := workflowrt.Held(f.profile.journal); f.profile.journal.Journal != f.store || f.workflow.Joined() != held || f.profile.retained().Tasks != 1 || len(f.profile.ownedClients()) != 1 || f.task.pipe.launches.Load() != 0 {
		t.Fatal("constructed a new runtime owner or launched on selection")
	}
	if _, err = f.store.ReadWorkflow(ctx, "workflow"); !errors.Is(err, task.ErrNotFound) {
		t.Fatal("construction activated or persisted workflow", err)
	}
	report, err := f.workflow.Activate(ctx, workflowProfilePlan(), workflowProfileBudget())
	if err != nil || len(report.Started) != 1 || report.Steps[0].State != wf.Running {
		t.Fatal(report, err)
	}
	f.task.pipe.complete("turn-1")
	report, err = f.workflow.Reconnect(ctx, "workflow", workflowProfileBudget())
	if err != nil || report.Steps[0].State != wf.Completed || !report.Steps[0].Accepted || len(report.Started) != 0 || f.delivery.calls.Load() != 0 {
		t.Fatal(report, err)
	}
	report, err = f.workflow.Deliver(ctx, "workflow")
	if err != nil || report.Steps[0].Delivery != wf.DeliveryAcknowledged || f.delivery.calls.Load() != 1 {
		t.Fatal(report, err)
	}
	if _, err = f.workflow.Deliver(ctx, "workflow"); err != nil || f.delivery.calls.Load() != 1 {
		t.Fatal("replayed original parent delivery", err)
	}
	if f.task.pipe.count("thread/start") != 1 || f.task.pipe.count("turn/start") != 1 || f.task.pipe.launches.Load() != 1 {
		t.Fatal("new provider lifetime or task engine")
	}
}

func TestWorkflowProfileRejectsWrongOriginalAssociationBeforeAnyEffect(t *testing.T) {
	for _, change := range []string{"memory-journal", "missing-scope", "different-epoch", "duplicate-task", "wrong-parent", "missing-chat", "other-chat", "nil-composer", "invalid-capacity", "closed"} {
		t.Run(change, func(t *testing.T) {
			f := workflowProfileSetup(t, false, 1)
			input := f.inputForWorkflow()
			var composer capability.WorkflowComposer = f.composer
			switch change {
			case "memory-journal":
				f.profile.journal.Journal = f.task.store
			case "missing-scope":
				input.Scope = nil
			case "different-epoch":
				input.Scope[0].TaskEpoch = 9
			case "duplicate-task":
				input.Scope = append(input.Scope, input.Scope[0])
			case "wrong-parent":
				input.Parent.TurnID = "wrong-parent"
			case "missing-chat":
				input.ChatHandle = "missing"
			case "other-chat":
				other, err := createTurn(context.Background(), f.chat.ingress, "other", chatComputerInput(true))
				if err != nil {
					t.Fatal(err)
				}
				input.ChatHandle = other.HandleId
			case "nil-composer":
				composer = nil
			case "invalid-capacity":
				input.Capacity = 0
			case "closed":
				if err := f.profile.Close(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := f.profile.captureWorkflow(context.Background(), composer, input); err == nil {
				t.Fatal("substituted association accepted")
			}
			if f.task.pipe.launches.Load() != 0 || f.profile.retained().Tasks != 1 || f.profile.retained().Routes != 1 || f.delivery.calls.Load() != 0 {
				t.Fatal("constructor created provider or owner effects")
			}
		})
	}
}

func TestWorkflowProfileUnselectedPlanAndSelectionRefusedBeforeReservation(t *testing.T) {
	for _, change := range []string{"task", "parent", "selection"} {
		t.Run(change, func(t *testing.T) {
			f := workflowProfileSetup(t, false, 1)
			plan := workflowProfilePlan()
			switch change {
			case "task":
				plan.Steps[0].TaskID = "not-selected"
			case "parent":
				plan.Parent.TurnID = "other-parent"
			case "selection":
				f.composer.selection.ProjectID = "other-project"
			}
			report, err := f.workflow.Activate(context.Background(), plan, workflowProfileBudget())
			if change != "selection" && err == nil {
				t.Fatal("wrong plan accepted", report)
			}
			if f.task.pipe.launches.Load() != 0 || f.task.pipe.count("turn/start") != 0 {
				t.Fatal("unselected plan/selection dispatched")
			}
			if _, err = f.store.ReadWorkflowReservation(context.Background(), "workflow-create"); !errors.Is(err, task.ErrNotFound) {
				t.Fatal("unselected plan/selection reserved global capacity", err)
			}
		})
	}
}

func TestWorkflowProfileParentWithdrawalAndLostAckNeverReplay(t *testing.T) {
	for _, cut := range []string{"parent-before-constructor", "parent-after-compose", "provider-lost-ack"} {
		t.Run(cut, func(t *testing.T) {
			f := workflowProfileSetup(t, cut == "provider-lost-ack", 1)
			ctx := context.Background()
			if cut == "parent-before-constructor" {
				if err := f.chat.end(f.parent); err != nil {
					t.Fatal(err)
				}
				if _, err := f.profile.captureWorkflow(ctx, f.composer, f.inputForWorkflow()); err == nil {
					t.Fatal("closed original parent selected")
				}
				return
			}
			if cut == "parent-after-compose" {
				f.composer.before = func() {
					if err := f.chat.end(f.parent); err != nil {
						t.Fatal(err)
					}
				}
			}
			report, err := f.workflow.Activate(ctx, workflowProfilePlan(), workflowProfileBudget())
			if err != nil {
				t.Fatal(report, err)
			}
			if cut == "parent-after-compose" {
				if f.task.pipe.count("thread/start") != 0 || f.task.pipe.count("turn/start") != 0 {
					t.Fatal("parent withdrawal dispatched")
				}
				return
			}
			if report.Steps[0].State != wf.Unknown || f.task.pipe.count("turn/start") != 1 {
				t.Fatal(report)
			}
			for i := 0; i < 2; i++ {
				report, err = f.workflow.Reconnect(ctx, "workflow", workflowProfileBudget())
				if err != nil || report.Steps[0].State != wf.Unknown || len(report.Started) != 0 {
					t.Fatal(report, err)
				}
			}
			if _, err = f.workflow.Activate(ctx, workflowProfilePlan(), workflowProfileBudget()); err != nil || f.task.pipe.count("turn/start") != 1 || f.task.pipe.launches.Load() != 1 {
				t.Fatal("unknown original replayed", err)
			}
		})
	}
}

func TestWorkflowProfileCloseFencesEveryFacadeWithoutRepeatingCleanup(t *testing.T) {
	f := workflowProfileSetup(t, false, 1)
	ctx := context.Background()
	if _, err := f.workflow.Activate(ctx, workflowProfilePlan(), workflowProfileBudget()); err != nil {
		t.Fatal(err)
	}
	if err := f.profile.Close(ctx); err != nil {
		t.Fatal(err)
	}
	for _, operation := range []string{"activate", "reconnect", "cancel", "deliver", "resolve", "original", "selected"} {
		t.Run(operation, func(t *testing.T) {
			var err error
			switch operation {
			case "activate":
				_, err = f.workflow.Activate(ctx, workflowProfilePlan(), workflowProfileBudget())
			case "reconnect":
				_, err = f.workflow.Reconnect(ctx, "workflow", workflowProfileBudget())
			case "cancel":
				_, err = f.workflow.Cancel(ctx, "workflow")
			case "deliver":
				_, err = f.workflow.Deliver(ctx, "workflow")
			case "resolve":
				_, err = (workflowProfileRoutes{f.workflow}).Resolve(ctx, f.composer.selection)
			case "original":
				_, err = (workflowProfileRoutes{f.workflow}).Original(ctx, "task", "workflow-create")
			case "selected":
				_, err = (workflowProfileRoutes{f.workflow}).Selected(ctx, "task")
			}
			if err == nil {
				t.Fatal("closed profile facade stayed available")
			}
		})
	}
	if err := f.profile.Close(ctx); err != nil || f.closed.Load() != 1 || f.delivery.calls.Load() != 0 || f.task.pipe.count("turn/start") != 1 {
		t.Fatal("closed facade replayed cleanup/effect", err)
	}
}

func TestWorkflowProfileReadsOriginalEpochWhileMutationRouteStaysSelected(t *testing.T) {
	f := workflowProfileSetup(t, false, 1)
	ctx := context.Background()
	if _, err := f.workflow.Activate(ctx, workflowProfilePlan(), workflowProfileBudget()); err != nil {
		t.Fatal(err)
	}
	first := f.selected
	f.task.pipe.complete("turn-1")
	if _, err := f.workflow.Reconnect(ctx, "workflow", workflowProfileBudget()); err != nil {
		t.Fatal(err)
	}
	f.selected, f.chosen = f.selectTurn(t, 2), f.scope(2)
	input := f.inputForWorkflow()
	current, err := f.profile.captureWorkflow(ctx, f.composer, input)
	if err != nil {
		t.Fatal(err)
	}
	input.Scope[0].TaskEpoch = 999 // The facade retains values, not this input slice.
	routes := workflowProfileRoutes{current}
	original, err := routes.Original(ctx, "task", "workflow-create")
	if err != nil || original != first.Control() {
		t.Fatal("original epoch was retargeted", original, err)
	}
	selected, err := routes.Selected(ctx, "task")
	if err != nil || selected != f.selected.Control() {
		t.Fatal("current selected epoch lost", selected, err)
	}
	report, err := current.Reconnect(ctx, "workflow", workflowProfileBudget())
	if err != nil || report.Steps[0].State != wf.Completed || !report.Steps[0].Accepted || len(report.Started) != 0 {
		t.Fatal(report, err)
	}
	if f.task.pipe.count("turn/start") != 1 || f.profile.retained().Tasks != 1 || len(f.profile.ownedClients()) != 1 {
		t.Fatal("reconnect fabricated a new selection or provider effect")
	}
}

func TestWorkflowProfileRestartReadsOriginalUnknownWithoutRestoringAdmission(t *testing.T) {
	f := workflowProfileSetup(t, true, 1)
	ctx := context.Background()
	report, err := f.workflow.Activate(ctx, workflowProfilePlan(), workflowProfileBudget())
	if err != nil || report.Steps[0].State != wf.Unknown {
		t.Fatal(report, err)
	}
	if err = f.profile.Close(ctx); err != nil {
		t.Fatal(err)
	}
	store, err := taskrepo.OpenFilesystem(f.root)
	if err != nil {
		t.Fatal(err)
	}
	// Reopen with original, explicitly trusted selections, not a storage-derived
	// grant. The parent's actual existing Chat admission remains the same here.
	p := newTaskProfile(f.profile.peer, f.profile.owner, f.chat.ingress, store, store.Close, codexclient.NewNative().Clients)
	p.clients.New = f.profile.clients.New
	t.Cleanup(func() { _ = p.Close(context.Background()) })
	ingress, err := p.SelectCodex(ctx, f.input.turn())
	if err != nil {
		t.Fatal(err)
	}
	in := f.inputForWorkflow()
	w, err := p.captureWorkflow(ctx, f.composer, in)
	if err != nil {
		t.Fatal(err)
	}
	report, err = w.Reconnect(ctx, "workflow", workflowProfileBudget())
	if err != nil || report.Steps[0].State != wf.Unknown || len(report.Started) != 0 {
		t.Fatal(report, err)
	}
	if control, err := (workflowProfileRoutes{w}).Selected(ctx, "task"); err != nil || control != ingress.Control() {
		t.Fatal("reopen retained a different facade", err)
	}
	var route repo.SelectedJournal
	for _, turn := range p.retained("task").Selected["task"].Turns {
		route = turn.Route
	}
	if err = taskrepo.ProfileRoute(route).WithCurrent(ctx, func(current *task.CurrentBinding) error {
		if current != nil {
			t.Fatal("storage read restored admission")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = w.Activate(ctx, workflowProfilePlan(), workflowProfileBudget()); err != nil || f.task.pipe.launches.Load() != 1 || f.task.pipe.count("turn/start") != 1 {
		t.Fatal("original unknown was replayed after restart", err)
	}
}

func TestWorkflowProfileSharesCapacityWithOrdinaryOriginalTaskIngress(t *testing.T) {
	f := workflowProfileSetup(t, false, 1)
	ctx := context.Background()
	if _, err := f.workflow.Activate(ctx, workflowProfilePlan(), workflowProfileBudget()); err != nil {
		t.Fatal(err)
	}
	input := f.input
	input.Scope.TaskID = "ordinary-task"
	other, err := f.profile.SelectCodex(ctx, input.turn())
	if err != nil {
		t.Fatal(err)
	}
	if out, err := other.Create(ctx, "ordinary-create", TaskIngressCreateRequest{Message: "must share global capacity"}); err == nil && out.Receipt.State == "known" {
		t.Fatal("ordinary task bypassed original global capacity", out)
	}
	if f.task.pipe.count("thread/start") != 1 || f.task.pipe.count("turn/start") != 1 {
		t.Fatal("normal Task facade bypassed workflow occupancy")
	}
	if op, err := f.store.Lookup(ctx, "ordinary-create"); err != nil || op != nil {
		t.Fatal("capacity refusal created a second intent", op, err)
	}
}

func TestWorkflowProfileUnsupportedCancellationCannotReleaseRunningCapacity(t *testing.T) {
	f := workflowProfileSetup(t, false, 1)
	ctx := context.Background()
	resolved, err := (workflowProfileRoutes{f.workflow}).Resolve(ctx, f.composer.selection)
	if err != nil || resolved.Capabilities.Cancel {
		t.Fatal("invented independent Codex cancellation support", resolved, err)
	}
	if _, err := f.workflow.Activate(ctx, workflowProfilePlan(), workflowProfileBudget()); err != nil {
		t.Fatal(err)
	}
	report, err := f.workflow.Cancel(ctx, "workflow")
	if err != nil || report.Steps[0].State != wf.Running || report.Steps[0].Cancellation == wf.CancellationAcknowledged {
		t.Fatal("unsupported cancel qualified or made original Task terminal", report, err)
	}
	if op, err := f.store.Lookup(ctx, "workflow-cancel"); err != nil || op != nil {
		t.Fatal("unsupported cancel created an effect intent", op, err)
	}
	other := wf.Plan{ID: "second", Parent: workflowProfilePlan().Parent, Steps: []wf.Step{{ID: "other", TaskID: "other-task", OperationID: "other-create", CancelOperationID: "other-cancel", DeliveryOperationID: "other-deliver", Output: wf.Output{Kind: wf.OutputText, MaxBytes: 64}}}}
	if _, err := f.store.SaveWorkflow(ctx, other, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.ReserveWorkflow(ctx, "second", "other-task", "other-create"); !errors.Is(err, task.ErrState) {
		t.Fatal("unsupported cancel freed original capacity", err)
	}
	if f.task.pipe.count("turn/start") != 1 {
		t.Fatal("unsupported cancellation dispatched")
	}
}

func TestWorkflowProfileOriginalFacadeIsNotSubstitutedByLaterTaskEpoch(t *testing.T) {
	f := workflowProfileSetup(t, false, 1)
	ctx := context.Background()
	if _, err := f.workflow.Activate(ctx, workflowProfilePlan(), workflowProfileBudget()); err != nil {
		t.Fatal(err)
	}
	f.task.pipe.complete("turn-1")
	if _, err := f.workflow.Reconnect(ctx, "workflow", workflowProfileBudget()); err != nil {
		t.Fatal(err)
	}
	second := f.selectTurn(t, 2)
	if _, err := second.Continue(ctx, "follow-2", TaskIngressContinueRequest{DispatchID: "workflow-create", Message: "ordinary exact original follow-up"}); err != nil {
		t.Fatal(err)
	}
	routes := workflowProfileRoutes{f.workflow}
	if _, err := routes.Original(ctx, "task", "follow-2"); !errors.Is(err, wf.ErrWorkflowIdentity) {
		t.Fatal("captured workflow adopted later unselected epoch", err)
	}
	if actual, err := routes.Selected(ctx, "task"); err != nil || actual != f.selected.Control() {
		t.Fatal("captured current scope was silently moved", actual, err)
	}
	report, err := f.workflow.Reconnect(ctx, "workflow", workflowProfileBudget())
	if err != nil || report.Steps[0].State != wf.Completed || !report.Steps[0].Accepted {
		t.Fatal("new running dispatch replaced retained original outcome", report, err)
	}
	if f.task.pipe.count("turn/start") != 2 {
		t.Fatal("read replayed another provider operation")
	}
}

func TestWorkflowProfileFullCapturedBindingAndCloseDuringComposeFenceEffects(t *testing.T) {
	for _, cut := range []string{"binding", "close"} {
		t.Run(cut, func(t *testing.T) {
			f := workflowProfileSetup(t, false, 1)
			ctx := context.Background()
			f.composer.before = func() {
				if cut == "binding" {
					f.task.authority.binding.HostID = "another-host"
				} else if err := f.profile.Close(ctx); err != nil {
					t.Fatal(err)
				}
			}
			_, err := f.workflow.Activate(ctx, workflowProfilePlan(), workflowProfileBudget())
			if cut == "close" && err == nil {
				t.Fatal("late closed result disclosed as active")
			}
			if f.task.pipe.count("turn/start") != 0 || f.task.pipe.count("thread/start") != 0 || f.delivery.calls.Load() != 0 {
				t.Fatal("late identity/close admitted effects")
			}
			store := f.store
			if cut == "close" {
				var openErr error
				store, openErr = taskrepo.OpenFilesystem(f.root)
				if openErr != nil {
					t.Fatal(openErr)
				}
				defer store.Close()
			}
			if reservation, err := store.ReadWorkflowReservation(ctx, "workflow-create"); !errors.Is(err, task.ErrNotFound) || reservation != nil {
				t.Fatal("late identity/close consumed callback", reservation, err)
			}
		})
	}
}

// A withdrawal during a round is reported instead of what the engine answered,
// and a withdrawal before it keeps the engine from starting.
func TestWorkflowProfileWithdrawalWinsAroundEveryRound(t *testing.T) {
	for _, operation := range []string{"activate", "reconnect", "cancel", "deliver"} {
		for _, when := range []string{"before", "during"} {
			t.Run(operation+"/"+when, func(t *testing.T) {
				f := workflowProfileSetup(t, false, 1)
				ctx := context.Background()
				if operation != "activate" {
					if _, err := f.workflow.Activate(ctx, workflowProfilePlan(), workflowProfileBudget()); err != nil {
						t.Fatal(err)
					}
				}
				if operation == "deliver" {
					f.task.pipe.complete("turn-1")
					if _, err := f.workflow.Reconnect(ctx, "workflow", workflowProfileBudget()); err != nil {
						t.Fatal(err)
					}
				}
				var reached atomic.Bool
				withdraw := func() {
					if !reached.Swap(true) {
						f.profile.journal.Journal = f.task.store
					}
				}
				sent := f.task.pipe.methods()
				if when == "before" {
					withdraw()
				} else {
					switch operation {
					case "activate":
						f.composer.before = withdraw
					case "deliver":
						f.delivery.before = withdraw
					default:
						f.task.pipe.notifications = func(taskIngressTestRPC) [][]byte {
							withdraw()
							return nil
						}
					}
				}
				var report wf.Report
				var err error
				switch operation {
				case "activate":
					report, err = f.workflow.Activate(ctx, workflowProfilePlan(), workflowProfileBudget())
				case "reconnect":
					report, err = f.workflow.Reconnect(ctx, "workflow", workflowProfileBudget())
				case "cancel":
					report, err = f.workflow.Cancel(ctx, "workflow")
				case "deliver":
					report, err = f.workflow.Deliver(ctx, "workflow")
				}
				if !reached.Load() || err != wf.ErrWorkflowIdentity || report.WorkflowID != "" || report.Steps != nil || report.Started != nil {
					t.Fatal("engine result outlived the withdrawn owner", reached.Load(), report, err)
				}
				if when != "before" {
					return
				}
				if !slices.Equal(sent, f.task.pipe.methods()) || f.delivery.calls.Load() != 0 {
					t.Fatal("round started over a withdrawn owner", f.task.pipe.methods())
				}
				if operation == "activate" {
					if _, err := f.store.ReadWorkflow(ctx, "workflow"); !errors.Is(err, task.ErrNotFound) {
						t.Fatal("withdrawn activation persisted its plan", err)
					}
				}
			})
		}
	}
}

func TestWorkflowProfileReplacedChatTurnIsRefused(t *testing.T) {
	for _, change := range []string{"conversation", "binding"} {
		t.Run(change, func(t *testing.T) {
			f := workflowProfileSetup(t, false, 1)
			held, err := f.chat.ingress.Get(f.input.ChatHandle)
			if err != nil {
				t.Fatal(err)
			}
			binding, live := held.Binding, held.Conversation
			if change == "binding" {
				binding.TurnGeneration++
			} else {
				other := *live
				live = &other
			}
			_, retainErr := f.chat.ingress.Retain(held.ID, binding, live, nil)
			selected, err := (workflowProfileRoutes{f.workflow}).Selected(context.Background(), "task")
			if change == "binding" {
				if retainErr == nil || err != nil || selected != f.selected.Control() {
					t.Fatal("refused binding changed the workflow", retainErr, err)
				}
			} else if retainErr != nil || err != wf.ErrWorkflowIdentity {
				t.Fatal("replaced chat turn kept its workflow", retainErr, err)
			}
		})
	}
}

// workflowProfileParents records every parent read in the order it was asked.
type workflowProfileParents struct {
	admitted int
	shared   *workflowProfileParentPeer
	share    bool
	calls    []int
	during   func()
}

type workflowProfileParentPeer struct {
	peerport.ProfileParent
	log   *workflowProfileParents
	label int
}

func (p *workflowProfileParentPeer) RecheckParent(ctx context.Context, parent task.Parent) error {
	p.log.calls = append(p.log.calls, p.label)
	err := p.ProfileParent.RecheckParent(ctx, parent)
	if p.log.during != nil {
		p.log.during()
	}
	return err
}

// observe rebuilds the profile's lifetime over the same collaborators with every
// admitted parent wrapped.
func (log *workflowProfileParents) observe(p *TaskProfile) {
	chats := parentpeer.Chats(func(handle string) (parentpeer.Turn, error) {
		h, err := p.chat.Get(handle)
		if err != nil {
			return parentpeer.Turn{}, err
		}
		return parentpeer.Turn{Binding: h.Binding, Admission: h.Conversation.Admission}, nil
	})
	p.serve(profile.New(profile.Dependencies{OwnerID: p.owner, ProfileID: p.peer.ProfileId, BackendGeneration: p.peer.BackendGeneration,
		Bound:   func() bool { return taskProfileIdentity(p.peer, p.owner, p.chat) },
		Journal: p.journal, Clients: p.clients, Gate: &p.gate, Closed: &p.closed,
		Missing: taskchild.Missing, Refuse: profile.Refuse, Classify: profile.RuntimeFailure,
		Chats: func(handle string) (peerport.ProfileChat, error) {
			chat, err := chats(handle)
			if err != nil {
				return peerport.ProfileChat{}, err
			}
			admission := chat.Admission
			chat.Admission = func() (func(task.Parent) (peerport.ProfileParent, error), error) {
				selector, err := admission()
				if err != nil {
					return nil, err
				}
				return func(parent task.Parent) (peerport.ProfileParent, error) {
					peer, err := selector(parent)
					if err != nil {
						return nil, err
					}
					if log.share && log.shared != nil {
						return log.shared, nil
					}
					log.admitted++
					wrapped := &workflowProfileParentPeer{ProfileParent: peer, log: log, label: log.admitted}
					log.shared = wrapped
					return wrapped, nil
				}, nil
			}
			return chat, nil
		}}))
}

// workflowProfilePair selects "task" and then "another" and captures both in the
// reverse order, over a durable journal.
type workflowProfilePair struct {
	*taskProfileTestFixture
	composer *workflowProfileComposer
	workflow *WorkflowProfile
}

func workflowProfilePairSetup(t *testing.T, log *workflowProfileParents, change func(*CodexTaskTurn)) *workflowProfilePair {
	t.Helper()
	f := taskProfileTestSetup(t, false)
	if log != nil {
		log.observe(f.profile)
	}
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	var st unix.Stat_t
	if err = unix.Lstat(path, &st); err != nil {
		t.Fatal(err)
	}
	store, err := taskrepo.OpenFilesystem(taskrepo.FilesystemRoot{ProfileID: f.profile.peer.ProfileId, Path: path, Device: uint64(st.Dev), Inode: uint64(st.Ino)})
	if err != nil {
		t.Fatal(err)
	}
	f.profile.journal.Journal, f.profile.journal.Retire = store, store.Close
	f.selectTurn(t, 1)
	second := f.input
	second.Scope.TaskID = "another"
	if change != nil {
		change(&second)
	}
	if _, err = f.profile.SelectCodex(context.Background(), second.turn()); err != nil {
		t.Fatal(err)
	}
	b := f.input.Selection.Binding
	x := &workflowProfilePair{taskProfileTestFixture: f, composer: &workflowProfileComposer{selection: capability.WorkflowSelection{Provider: string(b.Provider), ProjectID: b.ProjectID, WorkspaceID: b.WorkspaceID, ModelAlias: b.ModelAlias, Effort: b.Effort}}}
	x.workflow, err = f.profile.captureWorkflow(context.Background(), x.composer, profile.CaptureCommand{Scope: []task.CurrentBinding{second.Scope, f.input.Scope}, ChatHandle: f.input.ChatHandle, Parent: task.Parent(f.input.Parent), Capacity: 1})
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func TestWorkflowProfileParentRecheckAsksEachDistinctParentOnceInCaptureOrder(t *testing.T) {
	ctx := context.Background()
	parent := wf.Parent{ThreadID: "parent", TurnID: "parent-turn"}
	for _, share := range []bool{false, true} {
		t.Run(map[bool]string{false: "distinct", true: "shared"}[share], func(t *testing.T) {
			log := &workflowProfileParents{share: share}
			f := workflowProfilePairSetup(t, log, nil)
			log.calls = nil
			if err := (workflowProfileParent{f.workflow}).Recheck(ctx, parent); err != nil {
				t.Fatal(err)
			}
			want := []int{2, 1}
			if share {
				want = []int{1}
			}
			if !slices.Equal(log.calls, want) {
				t.Fatal("parents asked", log.calls, "want", want)
			}
			log.calls = nil
			if err := (workflowProfileParent{f.workflow}).Recheck(ctx, wf.Parent{ThreadID: "other", TurnID: "parent-turn"}); err != wf.ErrWorkflowIdentity || log.calls != nil {
				t.Fatal("foreign parent reached a peer", err, log.calls)
			}
			log.during = func() { f.profile.journal.Journal = f.task.store }
			if err := (workflowProfileParent{f.workflow}).Recheck(ctx, parent); err != wf.ErrWorkflowIdentity {
				t.Fatal("owner withdrawn during the parent reads was accepted", err)
			}
		})
	}
}

func TestWorkflowProfileSelectionMatchingTwoCapturedTasks(t *testing.T) {
	ctx := context.Background()
	t.Run("different-bindings", func(t *testing.T) {
		f := workflowProfilePairSetup(t, nil, func(in *CodexTaskTurn) {
			in.Selection.Binding.ConfigDigest = strings.Repeat("b", 64)
			in.Followup = codexclient.FollowupQualification{}
		})
		before := f.task.authority.resolves
		if out, err := (workflowProfileRoutes{f.workflow}).Resolve(ctx, f.composer.selection); out != nil || err != wf.ErrWorkflowIdentity || f.task.authority.resolves != before {
			t.Fatal("ambiguous selection was resolved", out, err)
		}
	})
	t.Run("one-binding", func(t *testing.T) {
		var own *taskRuntimeTestAuthority
		f := workflowProfilePairSetup(t, nil, func(in *CodexTaskTurn) {
			own = &taskRuntimeTestAuthority{binding: in.Selection.Binding}
			in.Authority = own
		})
		before := f.task.authority.resolves
		// The last capture answers: "task" follows "another" in the scope.
		if out, err := (workflowProfileRoutes{f.workflow}).Resolve(ctx, f.composer.selection); out == nil || err != nil || f.task.authority.resolves != before+1 || own.resolves != 0 {
			t.Fatal("equal bindings changed the answering control", out, err, own.resolves)
		}
	})
}

func TestWorkflowProfileEarlierTurnOfAnotherChatHandleIsNotAdopted(t *testing.T) {
	f := workflowProfileSetup(t, false, 1)
	ctx := context.Background()
	if _, err := f.workflow.Activate(ctx, workflowProfilePlan(), workflowProfileBudget()); err != nil {
		t.Fatal(err)
	}
	f.task.pipe.complete("turn-1")
	if _, err := f.workflow.Reconnect(ctx, "workflow", workflowProfileBudget()); err != nil {
		t.Fatal(err)
	}
	f.chat.finish(t, f.parent)
	next := chatComputerInput(true)
	next.PreviousHandle = &f.parent.ID
	f.input.ChatHandle = f.chat.start(t, "next-parent", next).ID
	f.selected, f.chosen = f.selectTurn(t, 2), f.scope(2)
	current, err := f.profile.captureWorkflow(ctx, f.composer, f.inputForWorkflow())
	if err != nil {
		t.Fatal(err)
	}
	if control, err := (workflowProfileRoutes{current}).Original(ctx, "task", "workflow-create"); control != nil || err != wf.ErrWorkflowIdentity {
		t.Fatal("control of another chat handle was adopted", control, err)
	}
}

// Nothing in production composes a workflow yet; wiring one is a separate
// decision with its own qualification.
func TestWorkflowProfileHasNoProductionCaller(t *testing.T) {
	var constructed, captured []string
	for _, root := range []string{"../../../apps/engine", "../../../cmd", "../../../pkg"} {
		if err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				return err
			}
			use := func(node ast.Node) bool {
				if name, ok := node.(*ast.Ident); ok && name.Name == "NewWorkflow" {
					constructed = append(constructed, path)
				} else if ok && name.Name == "CaptureWorkflow" {
					captured = append(captured, path)
				}
				return true
			}
			ast.Inspect(file, func(node ast.Node) bool {
				// Any use of the name counts, so a method value is caught too; a
				// declaration is not a use.
				if decl, ok := node.(*ast.FuncDecl); ok {
					if decl.Body != nil {
						ast.Inspect(decl.Body, use)
					}
					return false
				}
				return use(node)
			})
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Its one constructor is the only production mention, and nothing calls that.
	if constructed != nil || !slices.Equal(captured, []string{"../../../apps/engine/boot/container/newtask.go"}) {
		t.Fatal("a production caller composes a workflow", constructed, captured)
	}
}
