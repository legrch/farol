//go:build darwin || linux

package handoff

// The journal, the profile lifetime, the Task service, the handoff service and
// this ingress are the real ones. The Codex client, the publication, the lease
// and the revision reader are scripted, so nothing here says anything about a
// real Codex or a real connector.
import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/modules/task/app/ports/client"
	handoffsvc "github.com/legrch/farol/modules/task/app/services/handoff"
	"github.com/legrch/farol/modules/task/app/services/profile"
	"github.com/legrch/farol/modules/task/domain/task"
	providerclient "github.com/legrch/farol/modules/task/infra/clients/provider"
	"github.com/legrch/farol/modules/task/infra/id"
	"github.com/legrch/farol/modules/task/infra/intent"
	taskrepo "github.com/legrch/farol/modules/task/infra/repos/task"
	"golang.org/x/sys/unix"
)

type selection struct{ binding task.Binding }

func (s selection) Binding() task.Binding { return s.binding }
func (selection) Follows() bool           { return true }

// server is the scripted Codex: the turns it has and how often it was written to.
type server struct {
	mu    sync.Mutex
	sent  int
	turns map[string]clientport.Observation
}

type providerStub struct {
	*server
	dispatch func(context.Context, task.Intent) error
	closed   atomic.Int32
}

func (c *providerStub) Close(context.Context) error { c.closed.Add(1); return nil }
func (c *providerStub) Supports(context.Context, task.Binding) (task.Capabilities, error) {
	return task.Capabilities{Create: true}, nil
}
func (c *providerStub) Dispatch(ctx context.Context, d clientport.Dispatch, record func(task.Reference) error) (task.Receipt, error) {
	if err := c.dispatch(ctx, d.Intent); err != nil {
		return task.Receipt{}, err
	}
	at := task.Reference{ThreadID: "thread-" + d.Intent.TaskID, TurnID: "turn-" + d.Intent.OperationID}
	c.mu.Lock()
	c.sent++
	c.turns[at.TurnID] = clientport.Observation{Reference: at, Lifecycle: task.Running}
	c.mu.Unlock()
	return task.Receipt{State: task.Known, Reference: at, Lifecycle: task.Running}, record(at)
}
func (c *providerStub) DispatchObserved(ctx context.Context, d clientport.Dispatch, record func(task.Reference) error, _ func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	return c.Dispatch(ctx, d, record)
}
func (c *providerStub) Observe(_ context.Context, _ task.Binding, at task.Reference) (clientport.Observation, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.turns[at.TurnID], nil
}

// approved is the publication an owner granted, and the lifetime's clients.
type approved struct {
	server  *server
	grant   capability.HandoffGrant
	clients []*providerStub
}

func (a *approved) Current(context.Context) (*capability.HandoffGrant, error) {
	grant := a.grant
	grant.Authority = a
	return &grant, nil
}
func (a *approved) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return a.grant.Selection.Binding(), nil
}
func (a *approved) Recheck(context.Context, task.Binding) error { return nil }
func (a *approved) Head(context.Context, task.Root) (string, error) {
	return head, nil
}
func (a *approved) Now() time.Time { return time.Now() }
func (a *approved) Open(_ clientport.ProfileSelection, _ func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (clientport.ProfileClient, error) {
	client := &providerStub{server: a.server, dispatch: dispatch}
	a.clients = append(a.clients, client)
	return client, nil
}

type owned struct{ service *profile.Service }

func (o *owned) Close(ctx context.Context) error {
	_, err := o.service.Close(ctx, profile.CloseCommand{})
	return err
}

func journal(t *testing.T) *taskrepo.Profile {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(path, "journal")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		t.Fatal(err)
	}
	store, err := taskrepo.OpenFilesystem(taskrepo.FilesystemRoot{ProfileID: "profile", Path: path, Device: uint64(st.Dev), Inode: uint64(st.Ino)})
	if err != nil {
		t.Fatal(err)
	}
	return &taskrepo.Profile{Journal: store, Retire: store.Close}
}

func TestATaskIsCreatedAndReadThroughTheSharedLifetime(t *testing.T) {
	root := task.Root{Path: "/fixture/project", Device: "1", Inode: "2", GitCommonDirectory: "/fixture/project/.git"}
	codex := &server{turns: map[string]clientport.Observation{}}
	publication := &approved{server: codex, grant: capability.HandoffGrant{
		Origin:    clientport.ProfileOrigin{ProfileID: "profile", BackendGeneration: "generation", OwnerID: "owner"},
		Selection: selection{task.Binding{Provider: task.Codex, ProfileID: "profile", HostID: "codex", ProjectID: "project", WorkspaceID: "workspace", Project: root, Writer: root, ModelAlias: "alias", Model: "model", Effort: "high", ConfigDigest: strings.Repeat("a", 64)}},
		Sandbox:   "workspace-write", ApprovalPolicy: "on-request", ExpiresAt: time.Now().Add(time.Hour), See: true, Control: true,
		Capabilities: task.Capabilities{Create: true},
	}}
	var kept *taskrepo.Profile
	opens := 0
	shared := NewShared(nil, func() (*owned, error) {
		opens++
		kept = journal(t)
		return &owned{profile.New(profile.Dependencies{OwnerID: "owner", ProfileID: "profile", BackendGeneration: "generation",
			Bound: func() bool { return true }, Journal: kept, Clients: publication, Gate: &sync.Mutex{}, Closed: &atomic.Bool{}, Missing: func(v any) bool { return v == nil }})}, nil
	})
	var writes []bool
	leased := func(write bool) func(context.Context) (time.Time, func(context.Context) error, error) {
		return func(context.Context) (time.Time, func(context.Context) error, error) {
			writes = append(writes, write)
			return time.Now().Add(20 * time.Second), func(context.Context) error { return nil }, nil
		}
	}
	ingress := New(Config{Rights: Rights{See: true, Control: true}, Grants: publication, Budget: deadlines(), Retire: shared.Retire,
		Tasks: func() (Tasks, error) {
			lifetime, err := shared.Open()
			return Served(lifetime.service, err, Turns{Fingerprint: intent.Fingerprint, Progress: providerclient.NewProgress, Budget: deadlines()},
				handoffsvc.Dependencies{Origin: publication.grant.Origin, Journal: kept, Grants: publication, Revisions: publication, IDs: id.Random{}, Clock: publication})
		}})
	methods := ingress.Methods(nil, Slot{Read: leased(false), Write: leased(true), Published: func(context.Context) error { return nil }})

	var catalogued wire.TaskHandoffCatalogue
	call(t, methods, "task.handoff.catalogue", "", struct{}{}, &catalogued)
	if len(catalogued.Projects) != 1 || catalogued.Projects[0].Revision == nil || *catalogued.Projects[0].Revision != head || !catalogued.Projects[0].Capabilities.Create {
		t.Fatal(catalogued)
	}
	create := wire.TaskHandoffCreate{DeadlineMillis: deadline(), ProjectId: "project", ExpectedRevision: strings.Repeat("f", 40), Message: "do the work"}
	if out := call(t, methods, "task.handoff.create", "operation-stale", create, nil); out.Status != "refused" || out.Code != "TASK_REVISION_CHANGED" || out.Data != nil {
		t.Fatal(out.Status, out.Code)
	}
	create.ExpectedRevision = head
	var made, again wire.TaskHandoffMutation
	writes = nil
	call(t, methods, "task.handoff.create", "operation-one", create, &made)
	if !made.Accepted || made.Receipt.State != "known" || made.DispatchId == nil || *made.DispatchId != "operation-one" || codex.sent != 1 || len(writes) != 1 || !writes[0] {
		t.Fatal(made, codex.sent, writes)
	}
	create.DeadlineMillis = deadline()
	call(t, methods, "task.handoff.create", "operation-one", create, &again)
	if again.TaskId != made.TaskId || codex.sent != 1 {
		t.Fatal("a repeat sent a second turn", again, codex.sent)
	}
	second := create
	second.DeadlineMillis = deadline()
	if out := call(t, methods, "task.handoff.create", "operation-two", second, nil); out.Status != "refused" || out.Code != "TASK_PROJECT_BUSY" {
		t.Fatal("a second worker in one folder", out.Status, out.Code)
	}

	var listed wire.TaskHandoffList
	writes = nil
	call(t, methods, "task.handoff.list", "", wire.TaskHandoffListRequest{}, &listed)
	if len(listed.Rows) != 1 || listed.Rows[0].TaskId != made.TaskId || listed.Rows[0].Lifecycle != "running" || len(writes) != 1 || writes[0] {
		t.Fatal(listed, writes)
	}
	turn := "turn-operation-one"
	codex.mu.Lock()
	ended := codex.turns[turn]
	ended.Lifecycle, ended.Result = task.Completed, "done"
	codex.turns[turn] = ended
	codex.mu.Unlock()
	var status wire.TaskHandoffStatus
	call(t, methods, "task.handoff.status", "", wire.TaskHandoffStatusRequest{TaskId: made.TaskId}, &status)
	if status.Row.Lifecycle != "completed" || status.Reference.TurnId == nil || *status.Reference.TurnId != turn || status.Capabilities.Create {
		t.Fatal(status)
	}
	var result wire.TaskHandoffResult
	call(t, methods, "task.handoff.result", "", wire.TaskHandoffResultRequest{TaskId: made.TaskId, DispatchId: "operation-one"}, &result)
	if result.Text != "done" || !result.Retained || result.Lifecycle != "completed" {
		t.Fatal(result)
	}
	var operation wire.TaskHandoffOperation
	call(t, methods, "task.handoff.operation", "", wire.TaskHandoffOperationRequest{OperationId: "operation-one"}, &operation)
	if operation.Action != "create" || operation.TaskId != made.TaskId || !operation.Accepted {
		t.Fatal(operation)
	}
	if out := call(t, methods, "task.handoff.operation", "", wire.TaskHandoffOperationRequest{OperationId: "operation-stale"}, nil); out.Status != "refused" || out.Code != "TASK_NOT_FOUND" {
		t.Fatal("a refused create was stored", out.Status, out.Code)
	}

	// The run ends once: every client is closed and nothing is served after.
	if err := ingress.Retire(context.Background()); err != nil || opens != 1 {
		t.Fatal(err, opens)
	}
	for _, client := range publication.clients {
		if client.closed.Load() == 0 {
			t.Fatal("a client outlived the run")
		}
	}
	if out := call(t, methods, "task.handoff.list", "", wire.TaskHandoffListRequest{}, nil); out.Status != "unavailable" || out.Code != "TASK_UNAVAILABLE" {
		t.Fatal(out.Status, out.Code)
	}
	if _, err := shared.Open(); err != task.ErrUnavailable {
		t.Fatal("the lifetime reopened", err)
	}
}

func TestBuildNeedsTheOriginalClientAndAppliesOnlyCreate(t *testing.T) {
	turns := Turns{Fingerprint: intent.Fingerprint, Progress: providerclient.NewProgress, Budget: deadlines()}
	for name, build := range map[string]func() (capability.HandoffTurn, error){
		"a client that cannot read a turn": func() (capability.HandoffTurn, error) {
			return turns.Build(nil, &struct{ clientport.ProfileClient }{}, nil, false)
		},
		"no budget": func() (capability.HandoffTurn, error) {
			return Turns{}.Build(nil, &providerStub{}, nil, false)
		},
		"no route": func() (capability.HandoffTurn, error) { return turns.Build(nil, &providerStub{}, nil, true) },
	} {
		if built, err := build(); built != nil || err == nil {
			t.Fatal(name, built, err)
		}
	}
	for _, action := range []task.Action{task.Continue, task.Message, task.Cancel, task.Resume} {
		if receipt, err := (turn{}).Apply(context.Background(), capability.HandoffEffect{Action: action}); err != task.ErrUnsupported || receipt != (task.Receipt{}) {
			t.Fatal(action, receipt, err)
		}
	}
}

func TestServedKeepsTheFailureOfTheOpening(t *testing.T) {
	if tasks, err := Served(nil, task.ErrState, Turns{}, handoffsvc.Dependencies{}); tasks != nil || err != task.ErrState {
		t.Fatal(tasks, err)
	}
	if tasks, err := Served(nil, nil, Turns{}, handoffsvc.Dependencies{}); tasks != nil || err == nil {
		t.Fatal("a service without a lifetime", tasks, err)
	}
	if tasks, err := Served(&profile.Service{}, nil, Turns{}, handoffsvc.Dependencies{}); tasks != nil || err == nil {
		t.Fatal("a service without its ports", tasks, err)
	}
}
