package task_test

// Root lifetime + real current Chat owner + Task service/repository owner and
// concrete Codex RPC client. CPU journal and net.Pipe provider remain controlled;
// OpenTaskProfile/native storage, account, app selection and live Send are not run.
import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	taskchild "github.com/legrch/farol/apps/engine/modules/task/infra/child"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	hostprofile "github.com/legrch/farol/pkg/profile"
)

type taskProfileTestFixture struct {
	profile *TaskProfile
	chat    *chatComputerFixture
	parent  conversation.Turn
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

// taskProfileIdentity is the identity check composition holds its profile to.
func taskProfileIdentity(peer wire.Context, owner string, chat *container.ChatIngress) bool {
	return profile.Bound(peer, owner, chat, profile.Judges[wire.Context]{Owner: envelope.ValidID, Missing: taskchild.Missing,
		Peer: func(peer wire.Context) error { return envelope.ValidateValue("Context", peer) }})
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
	in.Scope = f.scope(epoch)
	g, err := f.profile.SelectCodex(context.Background(), in.turn())
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// scope is the turn that selectTurn selects at epoch.
func (f *taskProfileTestFixture) scope(epoch uint64) task.CurrentBinding {
	scope := f.input.Scope
	scope.TaskEpoch = epoch
	if epoch > 1 {
		scope.TurnID = "task-follow-up"
	}
	return scope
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

func TestTaskProfileOneOwnerAndOriginalClientAcrossExactFollowup(t *testing.T) {
	f := taskProfileTestSetup(t, false)
	ctx := context.Background()
	first := f.selectTurn(t, 1)
	owner := f.profile.retained("task").Selected["task"].Owner
	if f.task.pipe.launches.Load() != 0 || f.task.store.snapshot != nil {
		t.Fatal("selection created provider/admission")
	}
	created, err := first.Create(ctx, "create-1", TaskIngressCreateRequest{Message: "profile-owned task"})
	if err != nil || created.Receipt.State != controlct.Known {
		t.Fatal(created, err)
	}
	f.task.pipe.complete("turn-1")
	if _, err = first.Observe(ctx); err != nil {
		t.Fatal(err)
	}
	second := f.selectTurn(t, 2)
	if f.profile.retained("task").Selected["task"].Owner != owner || f.profile.retained().Tasks != 1 || len(f.profile.ownedClients()) != 1 {
		t.Fatal("new owner/client selected")
	}
	follow, err := second.Continue(ctx, "follow-2", TaskIngressContinueRequest{DispatchID: "create-1", Message: "same exact thread"})
	if err != nil || follow.Receipt.Reference.ThreadID != created.Receipt.Reference.ThreadID || follow.Receipt.Reference.TurnID != "turn-2" {
		t.Fatal(follow, err)
	}
	result, err := second.Result(ctx, TaskIngressDispatchRequest{DispatchID: "create-1"})
	if err != nil || result.Text != "retained turn-1" || result.Delivery != "not_observed" {
		t.Fatal(result, err)
	}
	if f.task.pipe.count("thread/start") != 1 || f.task.pipe.count("turn/start") != 2 || f.task.pipe.launches.Load() != 1 {
		t.Fatal("wrong original lifetime")
	}
	if err = f.profile.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = second.Resolve(ctx); err == nil {
		t.Fatal("closed facade still exposed")
	}
	if _, err = f.profile.SelectCodex(ctx, f.input.turn()); err == nil {
		t.Fatal("closed profile selected replacement")
	}
	if err = f.profile.Close(ctx); err != nil || f.closed.Load() != 1 {
		t.Fatal("close repeated", err, f.closed.Load())
	}
}

func TestTaskProfileRejectsSubstitutedSelectionBeforeProvider(t *testing.T) {
	for _, change := range []string{"profile", "owner", "parent", "model", "connection", "followup", "duplicate", "missing-parent-handle"} {
		t.Run(change, func(t *testing.T) {
			f := taskProfileTestSetup(t, false)
			_ = f.selectTurn(t, 1)
			in := f.input
			in.Scope.TaskEpoch = 2
			in.Scope.TurnID = "next"
			switch change {
			case "profile":
				in.Selection.Binding.ProfileID = "other-profile"
			case "owner":
				in.Scope.OwnerID = "other-owner"
			case "parent":
				in.Parent.TurnID = "other-parent"
			case "model":
				in.Selection.Binding.Model = "other-model"
			case "connection":
				in.Selection.SocketPath = "/fixture/other.sock"
			case "followup":
				in.Followup.Witness.SchemaSHA256 = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
			case "duplicate":
				in = f.input
			case "missing-parent-handle":
				in.ChatHandle = "missing"
			}
			if _, err := f.profile.SelectCodex(context.Background(), in.turn()); err == nil {
				t.Fatal("substitution admitted")
			}
			if f.profile.retained().Routes != 1 || f.profile.retained().Tasks != 1 || f.task.pipe.launches.Load() != 0 || f.task.store.snapshot != nil {
				t.Fatal("substitution changed owner or effects")
			}
		})
	}
}

func TestTaskProfileCurrentChatEndAndHostRecheckRemainIndependent(t *testing.T) {
	for _, cut := range []string{"parent-before-selection", "parent-after-selection", "host-after-selection"} {
		t.Run(cut, func(t *testing.T) {
			f := taskProfileTestSetup(t, false)
			ctx := context.Background()
			if cut == "parent-before-selection" {
				if err := f.chat.end(f.parent); err != nil {
					t.Fatal(err)
				}
				if _, err := f.profile.SelectCodex(ctx, f.input.turn()); err == nil {
					t.Fatal("inactive parent selected")
				}
				return
			}
			g := f.selectTurn(t, 1)
			if cut == "host-after-selection" {
				f.task.authority.errorRead = task.ErrIdentity
			} else if err := f.chat.end(f.parent); err != nil {
				t.Fatal(err)
			}
			if _, err := g.Create(ctx, "create-1", TaskIngressCreateRequest{Message: "must not send"}); err == nil {
				t.Fatal("withdrawn authority dispatched")
			}
			if f.task.pipe.count("thread/start") != 0 || f.task.pipe.count("turn/start") != 0 || f.task.store.snapshot != nil {
				t.Fatal("effect after withdrawal")
			}
		})
	}
}

func TestTaskProfileUnknownOriginalEffectCannotSelectReplacementLifetime(t *testing.T) {
	f := taskProfileTestSetup(t, true)
	ctx := context.Background()
	first := f.selectTurn(t, 1)
	unknown, err := first.Create(ctx, "lost-create", TaskIngressCreateRequest{Message: "one original effect"})
	if err != nil || unknown.Receipt.State != controlct.Uncertain {
		t.Fatal(unknown, err)
	}
	second := f.selectTurn(t, 2)
	if out, err := second.Create(ctx, "new-create", TaskIngressCreateRequest{Message: "no replacement"}); err == nil && out.Receipt.State == controlct.Known {
		t.Fatal(out)
	}
	if f.task.pipe.launches.Load() != 1 || f.task.pipe.count("thread/start") != 1 || f.task.pipe.count("turn/start") != 1 {
		t.Fatal("unknown effect restarted")
	}
}

func TestTaskProfileCloseUninitializedAndRetainedAfterCancellation(t *testing.T) {
	if err := (&container.TaskProfile{}).Close(context.Background()); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal(err)
	}
	f := taskProfileTestSetup(t, false)
	if err := f.profile.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := f.profile.Close(ctx); err != nil || f.closed.Load() != 1 {
		t.Fatal("retained cleanup replaced by cancelled read", err)
	}
}

func TestTaskProfileCloseFencesBeforeJournalRetirementAndRetainsError(t *testing.T) {
	f := taskProfileTestSetup(t, false)
	g := f.selectTurn(t, 1)
	ctx := context.Background()
	if _, err := g.Create(ctx, "create", TaskIngressCreateRequest{Message: "running"}); err != nil {
		t.Fatal(err)
	}
	original := errors.New("controlled-journal-close-unknown")
	f.profile.journal.Retire = func() error {
		f.closed.Add(1)
		if err := f.route(t, f.input.Scope).WithCurrent(ctx, func(b *task.CurrentBinding) error {
			if b != nil {
				t.Fatal("journal closed before admission fenced")
			}
			return nil
		}); err == nil {
			t.Fatal("route not fenced")
		}
		return original
	}
	if err := f.profile.Close(ctx); !errors.Is(err, original) {
		t.Fatal(err)
	}
	if err := f.profile.Close(ctx); !errors.Is(err, original) || f.closed.Load() != 1 {
		t.Fatal("unknown close retried", err)
	}
	if _, err := g.Create(ctx, "second", TaskIngressCreateRequest{Message: "blocked"}); err == nil {
		t.Fatal("closed facade dispatched")
	}
	if f.task.pipe.count("thread/start") != 1 {
		t.Fatal("extra provider effect")
	}
}

type taskProfileBlockedAdmission struct {
	*taskRuntimeTestMemory
	entered chan struct{}
	release chan struct{}
}

func (j *taskProfileBlockedAdmission) Admit(ctx context.Context, i task.Intent, r uint64, next task.Task) (*repo.Admission, error) {
	out, err := j.taskRuntimeTestMemory.Admit(ctx, i, r, next)
	close(j.entered)
	<-j.release
	return out, err
}

func TestTaskProfileCloseDefeatsLateAdmissionWithoutProviderSend(t *testing.T) {
	f := taskProfileTestSetup(t, false)
	j := &taskProfileBlockedAdmission{taskRuntimeTestMemory: f.task.store, entered: make(chan struct{}), release: make(chan struct{})}
	f.profile.journal.Journal = j
	g := f.selectTurn(t, 1)
	done := make(chan error, 1)
	go func() {
		_, err := g.Create(context.Background(), "create", TaskIngressCreateRequest{Message: "held admission"})
		done <- err
	}()
	select {
	case <-j.entered:
	case <-time.After(time.Second):
		t.Fatal("admission not entered")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := f.profile.Close(ctx); err != nil {
		t.Fatal(err)
	}
	close(j.release)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("late admission accepted")
		}
	case <-time.After(time.Second):
		t.Fatal("late admission did not settle")
	}
	if f.task.pipe.count("thread/start") != 0 || f.task.pipe.count("turn/start") != 0 {
		t.Fatal("provider dispatched after close")
	}
}

func TestTaskProfileParentWithdrawalDuringProviderQualificationPreventsSend(t *testing.T) {
	f := taskProfileTestSetup(t, false)
	g := f.selectTurn(t, 1)
	var catalogues atomic.Int32
	f.task.pipe.notifications = func(q taskIngressTestRPC) [][]byte {
		// First catalogue is Service.Resolve/Supports. The second is inside
		// concrete Client.Create after Task's durable admission and final check.
		if q.Method == "model/list" && catalogues.Add(1) == 2 {
			if err := f.chat.end(f.parent); err != nil {
				t.Errorf("controlled parent end: %v", err)
			}
		}
		return nil
	}
	out, err := g.Create(context.Background(), "create", TaskIngressCreateRequest{Message: "must not send after parent withdrawal"})
	if catalogues.Load() != 2 {
		t.Fatalf("did not reach concrete post-admission qualification: %d", catalogues.Load())
	}
	if f.task.pipe.count("thread/start") != 0 || f.task.pipe.count("turn/start") != 0 {
		t.Fatalf("parent revoked during concrete qualification still dispatched: thread=%d turn=%d out=%+v err=%v", f.task.pipe.count("thread/start"), f.task.pipe.count("turn/start"), out, err)
	}
}

func TestTaskProfileParentWithdrawalBetweenCreateWritesRetainsOriginalThread(t *testing.T) {
	f := taskProfileTestSetup(t, false)
	g := f.selectTurn(t, 1)
	f.task.pipe.notifications = func(q taskIngressTestRPC) [][]byte {
		if q.Method == "thread/start" {
			if err := f.chat.end(f.parent); err != nil {
				t.Errorf("controlled parent end: %v", err)
			}
		}
		return nil
	}
	_, _ = g.Create(context.Background(), "create", TaskIngressCreateRequest{Message: "thread created, parent withdrawn before turn"})
	if f.task.pipe.count("thread/start") != 1 || f.task.pipe.count("turn/start") != 0 {
		t.Fatalf("new turn after withdrawn parent: thread=%d turn=%d", f.task.pipe.count("thread/start"), f.task.pipe.count("turn/start"))
	}
	op, err := f.task.store.Lookup(context.Background(), "create")
	if err != nil || op == nil || op.Intent.OperationID != "create" || op.Receipt.State != task.Uncertain || op.Settled || op.Lineage.ThreadID != "thread-exact" {
		t.Fatal("original partial effect lost", op, err)
	}
	_, _ = g.Create(context.Background(), "changed-id", TaskIngressCreateRequest{Message: "no replay"})
	if f.task.pipe.count("thread/start") != 1 || f.task.pipe.launches.Load() != 1 {
		t.Fatal("replacement effect or client")
	}
}

func TestTaskProfileParentWithdrawalDuringContinueHistoryPreventsNewTurn(t *testing.T) {
	f := taskProfileTestSetup(t, false)
	ctx := context.Background()
	first := f.selectTurn(t, 1)
	if _, err := first.Create(ctx, "create", TaskIngressCreateRequest{Message: "original"}); err != nil {
		t.Fatal(err)
	}
	f.task.pipe.complete("turn-1")
	if _, err := first.Observe(ctx); err != nil {
		t.Fatal(err)
	}
	second := f.selectTurn(t, 2)
	f.task.pipe.notifications = func(q taskIngressTestRPC) [][]byte {
		if q.Method == "thread/turns/list" {
			if err := f.chat.end(f.parent); err != nil {
				t.Errorf("controlled parent end: %v", err)
			}
		}
		return nil
	}
	_, _ = second.Continue(ctx, "follow", TaskIngressContinueRequest{DispatchID: "create", Message: "same thread, parent must remain current"})
	if f.task.pipe.count("thread/start") != 1 || f.task.pipe.count("turn/start") != 1 || f.task.pipe.launches.Load() != 1 {
		t.Fatal("follow-up dispatched after parent withdrawal")
	}
	op, err := f.task.store.Lookup(ctx, "follow")
	if err != nil || op == nil || op.Receipt.State != task.Uncertain || op.Intent.Expected.ThreadID != "thread-exact" || op.Intent.Expected.TurnID != "turn-1" {
		t.Fatal("original exact parent lost", op, err)
	}
}

func TestTaskProfileDispatchGuardRejectsCrossedOriginalIntent(t *testing.T) {
	for _, field := range []string{"task", "turn", "operation", "parent", "digest", "action"} {
		t.Run(field, func(t *testing.T) {
			f := taskProfileTestSetup(t, false)
			factory := f.profile.clients.New
			f.profile.clients.New = func(selected codexclient.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*codexclient.Client, error) {
				return factory(selected, grant, func(ctx context.Context, original task.Intent) error {
					changed := original
					switch field {
					case "task":
						changed.TaskID = "other-task"
						changed.Admission.TaskID = "other-task"
					case "turn":
						changed.Admission.TurnID = "other-turn"
					case "operation":
						changed.OperationID = "other-operation"
					case "parent":
						changed.Parent.TurnID = "other-parent"
					case "digest":
						changed.Digest = "other-digest"
					case "action":
						changed.Action = task.Continue
					}
					return dispatch(ctx, changed)
				})
			}
			g := f.selectTurn(t, 1)
			_, _ = g.Create(context.Background(), "create", TaskIngressCreateRequest{Message: "bound original intent"})
			if f.task.pipe.count("thread/start") != 0 || f.task.pipe.count("turn/start") != 0 {
				t.Fatal("crossed intent reached provider write")
			}
			op, err := f.task.store.Lookup(context.Background(), "create")
			if err != nil || op == nil || op.Intent.OperationID != "create" || op.Intent.TaskID != "task" || op.Receipt.State != task.Uncertain {
				t.Fatal("original intent replaced or made repeatable", op, err)
			}
		})
	}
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

func TestTaskProfileDispatchRecheckOrder(t *testing.T) {
	for _, cut := range []string{"create", "message", "fenced-by-authority", "closed-by-parent", "cancelled"} {
		t.Run(cut, func(t *testing.T) {
			f := taskProfileTestSetup(t, false)
			ctx := context.Background()
			order := &taskProfileOrder{AdmissionJournal: f.task.store, Authority: f.task.authority, t: t, free: func() bool {
				if !f.profile.gate.TryLock() {
					return false
				}
				f.profile.gate.Unlock()
				return true
			}}
			f.profile.journal.Journal, f.input.Authority = order, order
			action := task.Create
			if cut == "message" {
				action = task.Message
			}
			// The provider client may return before its recheck does.
			checked := make(chan error, 1)
			var reached bool
			factory := f.profile.clients.New
			f.profile.clients.New = func(selected codexclient.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*codexclient.Client, error) {
				return factory(selected, grant, func(ctx context.Context, original task.Intent) error {
					if original.Action != action || reached {
						return dispatch(ctx, original)
					}
					reached, order.armed = true, true
					if cut == "cancelled" {
						var cancel context.CancelFunc
						ctx, cancel = context.WithCancel(ctx)
						cancel()
					}
					err := dispatch(ctx, original)
					order.armed = false
					checked <- err
					return err
				})
			}
			g := f.selectTurn(t, 1)
			switch cut {
			case "fenced-by-authority":
				order.onRecheck = func() { f.route(t, f.input.Scope).Fence() }
			case "closed-by-parent":
				order.onRead = func() {
					go func() { _ = f.profile.Close(context.Background()) }()
					for !f.profile.closed.Load() {
						runtime.Gosched()
					}
				}
			}
			_, _ = g.Create(ctx, "create", TaskIngressCreateRequest{Message: "ordered dispatch"})
			if cut == "message" {
				_, _ = g.Message(ctx, "steer", TaskIngressMessageRequest{DispatchID: "create", Message: "ordered steer"})
			}
			var result error
			select {
			case result = <-checked:
			case <-time.After(3 * time.Second):
				t.Fatal("dispatch recheck not reached")
			}
			want := map[string]string{"create": "lookup recheck parent", "message": "lookup read recheck parent", "fenced-by-authority": "lookup recheck", "closed-by-parent": "lookup recheck parent", "cancelled": ""}[cut]
			if got := strings.Join(order.calls, " "); got != want {
				t.Fatalf("dispatch recheck order %q, want %q", got, want)
			}
			switch cut {
			case "create", "message":
				if result != nil {
					t.Fatal(result)
				}
			default:
				// A close that already cancelled the client reaches the parent read first.
				withdrawn := errors.Is(result, task.ErrUnavailable) || cut == "closed-by-parent" && errors.Is(result, context.Canceled)
				if !withdrawn || f.task.pipe.count("thread/start") != 0 {
					t.Fatal("withdrawn lifetime dispatched", result)
				}
			}
		})
	}
}

// The parent read is the last wait before a provider write. Whatever withdraws
// the route during it stops that write, and the durable intention stays unknown.
func TestTaskProfileWithholdsTheWriteWhenTheRouteBreaksDuringTheParentRead(t *testing.T) {
	for _, c := range []struct {
		name          string
		writes, sends int
		cut           func(*testing.T, *taskProfileTestFixture)
	}{
		{"unreadable", 0, 0, func(_ *testing.T, f *taskProfileTestFixture) { f.task.store.unreadable.Store(true) }},
		{"fenced", 0, 0, func(t *testing.T, f *taskProfileTestFixture) { f.route(t, f.input.Scope).Fence() }},
		{"revoked", 0, 0, func(t *testing.T, f *taskProfileTestFixture) {
			if err := f.route(t, f.input.Scope).Revoke(context.Background()); err != nil {
				t.Error(err)
			}
		}},
		{"between-thread-and-turn", 1, 0, func(t *testing.T, f *taskProfileTestFixture) { f.route(t, f.input.Scope).Fence() }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := taskProfileTestSetup(t, false)
			order := &taskProfileOrder{AdmissionJournal: f.task.store, Authority: f.task.authority, t: t, free: func() bool { return true }}
			f.input.Authority = order
			rechecks := 0
			factory := f.profile.clients.New
			f.profile.clients.New = func(selected codexclient.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*codexclient.Client, error) {
				return factory(selected, grant, func(ctx context.Context, original task.Intent) error {
					rechecks++
					order.armed = rechecks == c.writes+1
					defer func() { order.armed = false }()
					return dispatch(ctx, original)
				})
			}
			g := f.selectTurn(t, 1)
			order.onRead = func() { c.cut(t, f) }
			out, err := g.Create(context.Background(), "create", TaskIngressCreateRequest{Message: "withheld"})
			if f.task.pipe.count("thread/start") != c.writes || f.task.pipe.count("turn/start") != c.sends {
				t.Fatal("write over a broken route", f.task.pipe.count("thread/start"), f.task.pipe.count("turn/start"))
			}
			if err != nil || out.Receipt.State != controlct.Uncertain {
				t.Fatal("outcome", out, err)
			}
			f.task.store.unreadable.Store(false)
			op, err := f.task.store.Lookup(context.Background(), "create")
			if err != nil || op == nil || op.Settled {
				t.Fatal("pending intention settled", op, err)
			}
		})
	}
}

// A journal that could not be read cannot record another turn, so selecting one
// is refused before anything is opened or registered.
func TestTaskProfileRefusesSelectionOverAnUnreadableJournal(t *testing.T) {
	for _, used := range []bool{false, true} {
		t.Run(fmt.Sprint("retained=", used), func(t *testing.T) {
			f := taskProfileTestSetup(t, false)
			ctx := context.Background()
			routes := 0
			if used {
				g := f.selectTurn(t, 1)
				f.task.store.unreadable.Store(true)
				if _, err := g.Observe(ctx); err == nil {
					t.Fatal("unreadable journal not observed")
				}
				routes = 1
			} else {
				f.task.store.unreadable.Store(true)
			}
			in := f.input
			in.Scope.TaskEpoch, in.Scope.TurnID = 2, "after-the-damage"
			g, err := f.profile.SelectCodex(ctx, in.turn())
			if g != nil {
				t.Fatal("handle that can never work", err)
			}
			runtimeFailure(t, err, "TASK_RUNTIME_UNAVAILABLE")
			if got := f.profile.retained(); got.Routes != routes || got.Tasks != routes || len(f.profile.ownedClients()) != routes || f.task.pipe.launches.Load() != 0 {
				t.Fatal("refused selection registered something", got)
			}
			if f.closed.Load() != 0 {
				t.Fatal("refusal released the journal")
			}
		})
	}
}

func TestTaskProfileClientIsBuiltAndRegisteredUnderOneLock(t *testing.T) {
	f := taskProfileTestSetup(t, false)
	factory := f.profile.clients.New
	f.profile.clients.New = func(selected codexclient.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*codexclient.Client, error) {
		if f.profile.gate.TryLock() {
			f.profile.gate.Unlock()
			t.Error("Close can pass between client construction and registration")
		}
		return factory(selected, grant, dispatch)
	}
	_ = f.selectTurn(t, 1)
	if len(f.profile.ownedClients()) != 1 {
		t.Fatal("client not registered")
	}
}

func TestTaskProfileCloseOrderJoinsErrorsAndWaiterStaysUnknown(t *testing.T) {
	f := taskProfileTestSetup(t, false)
	ctx := context.Background()
	factory := f.profile.clients.New
	var client *codexclient.Client
	f.profile.clients.New = func(selected codexclient.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*codexclient.Client, error) {
		built, err := factory(selected, grant, dispatch)
		client = built
		return built, err
	}
	g := f.selectTurn(t, 1)
	if _, err := g.Create(ctx, "create", TaskIngressCreateRequest{Message: "connected client"}); err != nil {
		t.Fatal(err)
	}
	reference := task.Reference{ThreadID: "thread-exact", TurnID: "turn-1"}
	if _, err := client.Observe(ctx, f.input.Selection.Binding, reference); err != nil {
		t.Fatal("connected original not observable", err)
	}
	original := errors.New("controlled-journal-close-unknown")
	entered, release := make(chan struct{}), make(chan struct{})
	f.profile.journal.Retire = func() error {
		if _, err := client.Observe(ctx, f.input.Selection.Binding, reference); err == nil {
			t.Error("journal closed before its client")
		}
		close(entered)
		<-release
		return original
	}
	first := make(chan error, 1)
	go func() { first <- f.profile.Close(ctx) }()
	<-entered
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := f.profile.Close(cancelled); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("unfinished cleanup was not unknown", err)
	}
	close(release)
	if err := <-first; !errors.Is(err, original) {
		t.Fatal(err)
	}
	for range 20 {
		if err := f.profile.Close(cancelled); !errors.Is(err, original) {
			t.Fatal("retained cleanup replaced by cancelled read", err)
		}
	}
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

func TestTaskProfileCloseJoinsClientAndJournalUncertainty(t *testing.T) {
	f := taskProfileTestSetup(t, false)
	ctx := context.Background()
	f.profile.clients.New = func(selected codexclient.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*codexclient.Client, error) {
		selection := selected.Selection
		return codexclient.New(codexclient.Options{Selection: selection, Followup: selected.Followup, Interrupt: selected.Interrupt, Boundary: taskProfileUnclosedBoundary{f.task.pipe}, Now: func() time.Time { return selection.GrantedAt.Add(time.Minute) }, Recheck: grant, RecheckDispatch: dispatch})
	}
	g := f.selectTurn(t, 1)
	if _, err := g.Create(ctx, "create", TaskIngressCreateRequest{Message: "connected client"}); err != nil {
		t.Fatal(err)
	}
	original := errors.New("controlled-journal-close-unknown")
	f.profile.journal.Retire = func() error { return original }
	if err := f.profile.Close(ctx); !errors.Is(err, task.ErrUnknown) || !errors.Is(err, original) {
		t.Fatal("a cleanup failure was dropped", err)
	}
}

// A Chat of another backend holds the right profile, owner and turn, and still
// selects nothing.
func TestTaskProfileRefusesAChatOfAnotherBackend(t *testing.T) {
	f := taskProfileTestSetup(t, false)
	peer := f.profile.peer
	peer.BackendGeneration = "other-backend"
	crossed := newTaskProfile(peer, f.profile.owner, f.profile.chat, f.task.store, f.profile.journal.Retire, f.profile.clients)
	g, err := crossed.SelectCodex(context.Background(), f.input.turn())
	if g != nil {
		t.Fatal("a crossed Chat selected a turn")
	}
	runtimeFailure(t, err, "TASK_RUNTIME_IDENTITY_MISMATCH")
	if len(crossed.ownedClients()) != 0 || f.task.pipe.launches.Load() != 0 {
		t.Fatal("a refused selection built a client")
	}
}

// An absent lifetime refuses every entry without a panic, and closing one is
// a no-op; a zero value was never composed and stays unavailable.
func TestTaskProfileAbsentAndZeroLifetimeRefusals(t *testing.T) {
	ctx := context.Background()
	var absent *container.TaskProfile
	if err := absent.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := absent.Available(ctx); err != task.ErrUnavailable {
		t.Fatal(err)
	}
	var failure *TaskRuntimeFailure
	if g, err := absent.SelectCodex(ctx, CodexTaskTurn{}.turn()); g != nil || !errors.As(err, &failure) || failure.Code != "TASK_RUNTIME_INPUT_INVALID" {
		t.Fatal(g, err)
	}
	if g, err := (&container.TaskProfile{}).SelectCodex(ctx, CodexTaskTurn{}.turn()); g != nil || err != task.ErrUnavailable {
		t.Fatal(g, err)
	}
	if err := (&container.TaskProfile{}).Available(ctx); err != task.ErrUnavailable {
		t.Fatal(err)
	}
	if w, err := absent.NewWorkflow(ctx, nil, profile.CaptureCommand{}); w != nil || err != task.ErrUnavailable {
		t.Fatal(w, err)
	}
	var uncomposed *TaskProfile
	if reader, err := uncomposed.SelectPublishedCodexRead(ctx, PublishedCodexReadSource{}); reader != nil || err != task.ErrUnavailable {
		t.Fatal(reader, err)
	}
	// Opening refuses an absent input before it asks for the Task child.
	chat := newChatComputerFixture(t)
	for name, open := range map[string]func() (*container.TaskProfile, error){
		"profile": func() (*container.TaskProfile, error) {
			return container.OpenTaskProfile(nil, chat.ingress.Peer(), "owner", chat.ingress, nil)
		},
		"chat": func() (*container.TaskProfile, error) {
			return container.OpenTaskProfile(&hostprofile.Qualified{}, chat.ingress.Peer(), "owner", nil, nil)
		},
		"owner": func() (*container.TaskProfile, error) {
			return container.OpenTaskProfile(&hostprofile.Qualified{}, chat.ingress.Peer(), "other", chat.ingress, nil)
		},
	} {
		p, err := open()
		if p != nil || !errors.As(err, &failure) || failure.Code != "TASK_RUNTIME_INPUT_INVALID" {
			t.Fatal(name, p, err)
		}
	}
	p, err := container.OpenTaskProfile(&hostprofile.Qualified{}, chat.ingress.Peer(), "owner", chat.ingress, nil)
	if p != nil || !errors.As(err, &failure) || failure.Code != "TASK_RUNTIME_OWNER_UNAVAILABLE" {
		t.Fatal(p, err)
	}
}
