package container

// Root lifetime + real current Chat owner + Task service/repository owner and
// concrete Codex RPC client. CPU journal and net.Pipe provider remain controlled;
// account, app selection and live Send are not run. The native test at the end
// opens a disposable profile instead.
import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	conversation "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
)

type taskProfileTestFixture struct {
	profile *TaskProfile
	chat    *chatComputerFixture
	parent  conversation.Turn
	task    *taskIngressTestFixture
	input   CodexTaskTurn
	clients *codexclient.ProfileClients
	closed  atomic.Int32
}

func taskProfileTestSetup(t *testing.T, drop bool) *taskProfileTestFixture {
	t.Helper()
	chat := newChatComputerFixture(t)
	parent := chat.start(t, "parent", chatComputerInput(true))
	f := taskIngressTestSetupProfile(t, drop, chat.ingress.Peer().ProfileId)
	x := &taskProfileTestFixture{chat: chat, parent: parent, task: f, clients: codexclient.NewNative().Clients}
	journal := &taskrepo.Profile{Journal: f.store, Retire: func() error { x.closed.Add(1); return nil }}
	x.profile = NewTaskProfile(TaskLifetime(chat.ingress.Peer(), "owner", chat.ingress, journal, x.clients, &sync.Mutex{}, &atomic.Bool{}), chat.ingress, journal)
	followup := codexclient.FollowupQualification{Selection: f.pipe.selection, Witness: codexclient.FollowupSchemaWitness{Kind: codexclient.FollowupSchemaKind, Protocol: f.pipe.selection.Protocol, BaseSchemaSHA256: f.pipe.selection.SchemaSHA256, SchemaSHA256: "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"}}
	x.clients.New = func(selected codexclient.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*codexclient.Client, error) {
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

// The profile that OpenTaskProfile opens holds the native journal alone, selects
// nothing by itself, and closes that same journal for reads and writes.
func TestNativeTaskProfileClosesItsOriginalJournal(t *testing.T) {
	_, runtime := retirementStorageFixture(t, false)
	chat := runtime.conversations
	p, err := OpenTaskProfile(runtime.profile, chat.Peer(), chat.Owner(), chat, codexclient.NewNative().Clients)
	if err != nil {
		t.Fatal(err)
	}
	journal, ok := p.journal.Journal.(*taskrepo.Filesystem)
	if retained := p.retained(); !ok || p.journal.Retire == nil || retained.Tasks != 0 || retained.Routes != 0 || len(p.ownedClients()) != 0 {
		t.Fatal("original native journal/no-turn composition missing")
	}
	ctx := context.Background()
	if snapshot, err := journal.Read(ctx, "unclaimed-task"); err != nil || snapshot != nil {
		t.Fatal("fresh journal is not known empty", err)
	}
	if operation, err := journal.Lookup(ctx, "unclaimed-operation"); err != nil || operation != nil {
		t.Fatal("fresh journal has an unexpected operation", err)
	}
	if err := p.Close(ctx); err != nil || p.journal.Journal != journal {
		t.Fatal("Close failed or replaced the journal", err)
	}
	if _, err := journal.Read(ctx, "unclaimed-task"); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal("original journal remained readable after Close", err)
	}
	if _, err := journal.Lookup(ctx, "unclaimed-operation"); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal("original journal remained available after Close", err)
	}
	// Closed load must fence mutations before input validation or any claim.
	if admission, err := journal.Admit(ctx, task.Intent{}, 0, task.Task{}); admission != nil || !errors.Is(err, task.ErrUnavailable) {
		t.Fatal("original closed journal accepted admission", err)
	}
	if err := journal.Invalidate(ctx, repo.Snapshot{}); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal("original closed journal accepted invalidation", err)
	}
}
