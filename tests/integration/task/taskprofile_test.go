package task_test

// Root lifetime + real current Chat owner + Task service/repository owner and
// concrete Codex RPC client. CPU journal and net.Pipe provider remain controlled;
// OpenProfile/native storage, account, app selection and live Send are not run.

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	admissioncap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/admission"
	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	boundaryclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/boundary"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
	"github.com/legrch/farol/tests/support/taskfixture"
)

type taskProfileTestFixture struct {
	profile *TaskProfile
	chat    *chatComputerFixture
	parent  heldTurn
	task    *taskfixture.TaskIngressTestFixture
	input   codexTurn
	closed  atomic.Int32
}

// codexTurn is the turn and the Codex that the handoff proofs work with.
type codexTurn struct {
	Scope     task.CurrentBinding
	Selection selectionclient.Selection
	Followup  selectionclient.FollowupQualification
}

func taskProfileTestSetup(t *testing.T, drop bool) *taskProfileTestFixture {
	t.Helper()
	chat := newChatComputerFixture(t)
	parent := chat.start(t, "parent", chatComputerInput(true))
	f := taskfixture.TaskIngressTestSetupProfile(t, drop, chat.ingress.Peer().ProfileId, func(s *selectionclient.Selection) { s.FullShell = true })
	x := &taskProfileTestFixture{
		chat:   chat,
		parent: parent,
		task:   f,
	}
	x.profile = newTaskProfile(chat.ingress.Peer(), "owner", chat.ingress, f.Store, func() error { x.closed.Add(1); return nil }, codexclient.NewNative().Clients)
	followup := selectionclient.FollowupQualification{
		Selection: f.Pipe.Selection,
		Witness: selectionclient.FollowupSchemaWitness{
			Kind:             selectionclient.FollowupSchemaKind,
			Protocol:         f.Pipe.Selection.Protocol,
			BaseSchemaSHA256: f.Pipe.Selection.SchemaSHA256,
			SchemaSHA256:     "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd",
		},
	}
	x.profile.clients.New = func(selected selectionclient.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*codexclient.Client, error) {
		selection := selected.Selection
		return codexclient.New(codexclient.Options{
			Selection:       selection,
			Followup:        selected.Followup,
			Interrupt:       selected.Interrupt,
			Boundary:        f.Pipe,
			Now:             func() time.Time { return selection.GrantedAt.Add(time.Minute) },
			Recheck:         grant,
			RecheckDispatch: dispatch,
		})
	}
	x.input = codexTurn{
		Scope:     f.Route.Selection(),
		Selection: f.Pipe.Selection,
		Followup:  followup,
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = x.profile.Close(ctx)
	})
	return x
}

// scope is the turn of the task at epoch.
func (f *taskProfileTestFixture) scope(epoch uint64) task.CurrentBinding {
	scope := f.input.Scope
	scope.TaskEpoch = epoch
	if epoch > 1 {
		scope.TurnID = "task-follow-up"
	}
	return scope
}

func (f *taskProfileTestFixture) route(t *testing.T, scope task.CurrentBinding) *admissioncap.Route {
	t.Helper()
	return f.profile.routes[scope]
}

type taskProfileBlockedAdmission struct {
	*taskfixture.TaskRuntimeTestMemory
	entered chan struct{}
	release chan struct{}
}

func (j *taskProfileBlockedAdmission) AdmitTask(ctx context.Context, p repoport.AdmitTaskParams) (*repoport.Admission, error) {
	out, err := j.TaskRuntimeTestMemory.AdmitTask(ctx, p)
	close(j.entered)
	<-j.release
	return out, err
}

// The lifetime's critical order is observed at the ports the dispatch recheck
// crosses: the journal of the retained route, then the selected authority. None of them is called under the profile lock.
type taskProfileOrder struct {
	repoport.AdmissionJournal
	peerport.Authority
	t         *testing.T
	free      func() bool
	armed     bool
	calls     []string
	onRecheck func()
}

func (o *taskProfileOrder) log(call string) {
	if !o.armed {
		return
	}
	if !o.free() {
		o.t.Error("profile lock held across a port call", call)
	}
	o.calls = append(o.calls, call)
}

func (o *taskProfileOrder) FindOperation(ctx context.Context, id string) (*repoport.OperationRecord, error) {
	o.log("lookup")
	return o.AdmissionJournal.FindOperation(ctx, id)
}

func (o *taskProfileOrder) FindTask(ctx context.Context, id string) (*repoport.Snapshot, error) {
	o.log("read")
	return o.AdmissionJournal.FindTask(ctx, id)
}

func (o *taskProfileOrder) Recheck(ctx context.Context, b task.Binding) error {
	o.log("recheck")
	if o.armed && o.onRecheck != nil {
		o.onRecheck()
	}
	return o.Authority.Recheck(ctx, b)
}

type taskProfileUnclosedBoundary struct {
	boundaryclient.Boundary
}

type taskProfileUnclosedProcess struct {
	boundaryclient.Process
}

func (p taskProfileUnclosedProcess) Close() error {
	_ = p.Process.Close()
	return domain.ErrUnknown // Controlled missing termination proof.
}

func (b taskProfileUnclosedBoundary) Launch(ctx context.Context, s selectionclient.Selection) (boundaryclient.Process, error) {
	process, err := b.Boundary.Launch(ctx, s)
	if err != nil {
		return nil, err
	}
	return taskProfileUnclosedProcess{process}, nil
}
