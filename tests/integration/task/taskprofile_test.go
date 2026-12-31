package task_test

// Root lifetime + real current Chat owner + Task service/repository owner and
// concrete Codex RPC client. CPU journal and net.Pipe provider remain controlled;
// OpenTaskProfile/native storage, account, app selection and live Send are not run.
import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	taskchild "github.com/legrch/farol/apps/engine/modules/task/infra/child"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/tests/support/taskfixture"
)

type taskProfileTestFixture struct {
	profile *TaskProfile
	chat    *chatComputerFixture
	parent  conversation.Turn
	task    *taskfixture.TaskIngressTestFixture
	input   codexTurn
	closed  atomic.Int32
}

// codexTurn is the turn and the Codex that the handoff proofs work with.
type codexTurn struct {
	Scope     task.CurrentBinding
	Selection codexclient.Selection
	Followup  codexclient.FollowupQualification
}

func taskProfileTestSetup(t *testing.T, drop bool) *taskProfileTestFixture {
	t.Helper()
	chat := newChatComputerFixture(t)
	parent := chat.start(t, "parent", chatComputerInput(true))
	f := taskfixture.TaskIngressTestSetupProfile(t, drop, chat.ingress.Peer().ProfileId, func(s *codexclient.Selection) { s.FullShell = true })
	x := &taskProfileTestFixture{chat: chat, parent: parent, task: f}
	x.profile = newTaskProfile(chat.ingress.Peer(), "owner", chat.ingress, f.Store, func() error { x.closed.Add(1); return nil }, codexclient.NewNative().Clients)
	followup := codexclient.FollowupQualification{Selection: f.Pipe.Selection, Witness: codexclient.FollowupSchemaWitness{Kind: codexclient.FollowupSchemaKind, Protocol: f.Pipe.Selection.Protocol, BaseSchemaSHA256: f.Pipe.Selection.SchemaSHA256, SchemaSHA256: "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"}}
	x.profile.clients.New = func(selected codexclient.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*codexclient.Client, error) {
		selection := selected.Selection
		return codexclient.New(codexclient.Options{Selection: selection, Followup: selected.Followup, Interrupt: selected.Interrupt, Boundary: f.Pipe, Now: func() time.Time { return selection.GrantedAt.Add(time.Minute) }, Recheck: grant, RecheckDispatch: dispatch})
	}
	x.input = codexTurn{Scope: f.Route.Selection(), Selection: f.Pipe.Selection, Followup: followup}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = x.profile.Close(ctx)
	})
	return x
}

// taskProfileIdentity is the identity check composition holds its profile to.
func taskProfileIdentity(peer wire.Context, owner string, chat *container.ChatIngress) bool {
	return profile.Bound(peer, owner, chat, profile.Judges[wire.Context]{Owner: envelope.ValidID, Missing: taskchild.Missing,
		Peer: func(peer wire.Context) error { return envelope.ValidateValue("Context", peer) }})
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

// retained is what the lifetime says it holds.
func (p *TaskProfile) retained() *profile.RetainedResult {
	out, _ := p.lifetime.Retained(context.Background(), profile.RetainedQuery{})
	return out
}

// ownedClients lists the purposes of the registered clients.
func (p *TaskProfile) ownedClients() []string {
	out, _ := p.lifetime.Retained(context.Background(), profile.RetainedQuery{Clients: true})
	return out.Clients
}

func (f *taskProfileTestFixture) route(t *testing.T, scope task.CurrentBinding) *taskrepo.Route {
	t.Helper()
	return f.profile.routes[scope]
}

type taskProfileBlockedAdmission struct {
	*taskfixture.TaskRuntimeTestMemory
	entered chan struct{}
	release chan struct{}
}

func (j *taskProfileBlockedAdmission) Admit(ctx context.Context, i task.Intent, r uint64, next task.Task) (*repo.Admission, error) {
	out, err := j.TaskRuntimeTestMemory.Admit(ctx, i, r, next)
	close(j.entered)
	<-j.release
	return out, err
}

// The lifetime's critical order is observed at the ports the dispatch recheck
// crosses: the journal of the retained route, then the selected authority and,
// last, the initiating parent. None of them is called under the profile lock.
type taskProfileOrder struct {
	repo.AdmissionJournal
	peerport.Authority
	t                 *testing.T
	free              func() bool
	armed             bool
	calls             []string
	onRecheck, onRead func()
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

func (o *taskProfileOrder) Lookup(ctx context.Context, id string) (*repo.Operation, error) {
	o.log("lookup")
	return o.AdmissionJournal.Lookup(ctx, id)
}

func (o *taskProfileOrder) Read(ctx context.Context, id string) (*repo.Snapshot, error) {
	o.log("read")
	return o.AdmissionJournal.Read(ctx, id)
}

func (o *taskProfileOrder) Recheck(ctx context.Context, b task.Binding) error {
	o.log("recheck")
	if o.armed && o.onRecheck != nil {
		o.onRecheck()
	}
	return o.Authority.Recheck(ctx, b)
}

func (o *taskProfileOrder) RecheckParent(ctx context.Context, parent task.Parent) error {
	o.log("parent")
	if o.armed && o.onRead != nil {
		o.onRead()
	}
	return o.Authority.RecheckParent(ctx, parent)
}

type taskProfileUnclosedBoundary struct{ codexclient.Boundary }

type taskProfileUnclosedProcess struct{ codexclient.Process }

func (p taskProfileUnclosedProcess) Close() error {
	_ = p.Process.Close()
	return task.ErrUnknown // Controlled missing termination proof.
}

func (b taskProfileUnclosedBoundary) Launch(ctx context.Context, s codexclient.Selection) (codexclient.Process, error) {
	process, err := b.Boundary.Launch(ctx, s)
	if err != nil {
		return nil, err
	}
	return taskProfileUnclosedProcess{process}, nil
}
