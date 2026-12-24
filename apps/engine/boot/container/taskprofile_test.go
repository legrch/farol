package container

// Root lifetime + real current Chat owner + Task service/repository owner and
// concrete Codex RPC client. CPU journal and net.Pipe provider remain controlled;
// OpenTaskProfile/native storage, account, app selection and live Send are not run.
import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	turndesktop "github.com/legrch/farol/apps/engine/modules/chat/desktop/turn"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	controlct "github.com/legrch/farol/apps/engine/modules/task/contracts/control"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
)

type taskProfileTestFixture struct {
	profile *TaskProfile
	chat    *chatComputerFixture
	parent  turndesktop.Handle
	task    *taskIngressTestFixture
	input   CodexTaskTurn
	closed  atomic.Int32
}

func taskProfileTestSetup(t *testing.T, drop bool) *taskProfileTestFixture {
	t.Helper()
	chat := newChatComputerFixture(t)
	parent := chat.start(t, "parent", chatComputerInput(true))
	f := taskIngressTestSetupProfile(t, drop, chat.ingress.Peer().ProfileId)
	x := &taskProfileTestFixture{chat: chat, parent: parent, task: f}
	x.profile = newTaskProfile(chat.ingress.Peer(), "owner", chat.ingress, f.store, func() error { x.closed.Add(1); return nil }, codexclient.NewNative().Clients)
	followup := codexclient.FollowupQualification{Selection: f.pipe.selection, Witness: codexclient.FollowupSchemaWitness{Kind: codexclient.FollowupSchemaKind, Protocol: f.pipe.selection.Protocol, BaseSchemaSHA256: f.pipe.selection.SchemaSHA256, SchemaSHA256: "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"}}
	x.profile.clients.New = func(selected codexclient.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*codexclient.Client, error) {
		selection := selected.Selection
		return codexclient.New(codexclient.Options{Selection: selection, Followup: selected.Followup, Interrupt: selected.Interrupt, Boundary: f.pipe, Now: func() time.Time { return selection.GrantedAt.Add(time.Minute) }, Recheck: grant, RecheckDispatch: dispatch})
	}
	x.input = CodexTaskTurn{Scope: f.route.Selection(), Selection: f.pipe.selection, Followup: followup, Authority: f.authority, ChatHandle: parent.ID, Parent: controlct.Parent{ThreadID: "parent", TurnID: "parent-turn"}}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = x.profile.Close(ctx)
	})
	return x
}

// CodexTaskTurn is one trusted Codex turn selection with its concrete values.
type CodexTaskTurn struct {
	Scope      task.CurrentBinding
	Selection  codexclient.Selection
	Followup   codexclient.FollowupQualification
	Interrupt  codexclient.InterruptQualification
	Authority  peerport.Authority
	Delivery   peerport.Delivery
	ChatHandle string
	Parent     controlct.Parent
}

func (in CodexTaskTurn) turn() capability.ProfileTurn {
	return capability.ProfileTurn{Scope: in.Scope, Selection: codexclient.ProfileSelection{Selection: in.Selection, Followup: in.Followup, Interrupt: in.Interrupt},
		Authority: in.Authority, Delivery: in.Delivery, ChatHandle: in.ChatHandle, Parent: task.Parent(in.Parent)}
}

func (f *taskProfileTestFixture) selectTurn(t *testing.T, epoch uint64) *TaskIngress {
	t.Helper()
	in := f.input
	in.Scope.TaskEpoch = epoch
	if epoch > 1 {
		in.Scope.TurnID = "task-follow-up"
	}
	g, err := f.profile.SelectCodex(context.Background(), in.turn())
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// retained is the lifetime's own copy of what it selected.
func (p *TaskProfile) retained(taskIDs ...string) *profile.RetainedResult {
	out, _ := p.lifetime.Retained(context.Background(), profile.RetainedQuery{TaskIDs: taskIDs})
	return out
}

// ownedClients is the lifetime's copy of the original clients it owns.
func (p *TaskProfile) ownedClients() map[clientport.ProfileClient]string {
	out, _ := p.lifetime.Retained(context.Background(), profile.RetainedQuery{Clients: true})
	return out.Clients
}

// route is the original Task route the lifetime retained for one turn.
func (f *taskProfileTestFixture) route(t *testing.T, scope task.CurrentBinding) *taskrepo.Route {
	t.Helper()
	record := f.profile.retained(scope.TaskID).Selected[scope.TaskID]
	if record == nil || record.Turns[scope].Route == nil {
		t.Fatal("turn not retained", scope)
	}
	return taskrepo.ProfileRoute(record.Turns[scope].Route)
}
