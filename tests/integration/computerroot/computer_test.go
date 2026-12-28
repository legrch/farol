package computerroot_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	chatct "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	computerpeer "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	executionsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	connectorrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/filesystem"
	admissionpeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/admission"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	taskct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/admission"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/tests/support/files"
)

// ComputerRoute names the selected route as these tests hold it.
type ComputerRoute = executionsvc.Route

// ComputerForChat takes the actual admitted handle's published facade and the
// already qualified native state owner. The immutable seal comes from its
// original admission, never decoded startup metadata or request correlation.
func ComputerForChat(store *accessrepo.Store, current *chatct.Current, seal executionsvc.Ceiling, native *filesystem.Workspace) (*executionsvc.Route, error) {
	if err := connectorrpc.Owned(store != nil, current != nil, native != nil); err != nil {
		return nil, err
	}
	peer, err := admissionpeer.NewChat(current)
	if err != nil {
		return nil, workspacerpc.RouteFailure(err)
	}
	return executionsvc.NewRoute(store, peer, seal, native, accessrepo.Clock{})
}

// ComputerForTask selects the exact delegated task facade once, independently
// of every desktop request. Boot keeps this route for that owner's lifetime.
func ComputerForTask(store *accessrepo.Store, current *taskct.Contract, seal executionsvc.Ceiling, native *filesystem.Workspace) (*executionsvc.Route, error) {
	if err := connectorrpc.Owned(store != nil, current != nil, native != nil); err != nil {
		return nil, err
	}
	peer, err := admissionpeer.NewTask(current)
	if err != nil {
		return nil, workspacerpc.RouteFailure(err)
	}
	return executionsvc.NewRoute(store, peer, seal, native, accessrepo.Clock{})
}

// Aggregate port doubles only: real Computer policy/leases and transport run,
// but no native Store, filesystem, Task/Chat journal or normal app is qualified.
type computerClockFixture struct{ now time.Time }

func (c *computerClockFixture) Now() time.Time { return c.now }

type computerCurrentFixture struct {
	binding *computerpeer.TaskBinding
	calls   int
}

func (c *computerCurrentFixture) WithCurrent(ctx context.Context, inspect func(*computerpeer.TaskBinding) error) error {
	c.calls++
	return inspect(c.binding)
}

type computerWorkspaceFixture struct {
	files.Unasked
	calls int
	after func()
}

func (w *computerWorkspaceFixture) Read(context.Context, computerstore.ReadRequest) (*computerstore.ReadResponse, error) {
	w.calls++
	if w.after != nil {
		w.after()
	}
	return &computerstore.ReadResponse{Text: "test", Bytes: 4, SHA256: strings.Repeat("a", 64), Physical: testWitness, ApprovedPhysical: testWitness}, nil
}

func (w *computerWorkspaceFixture) List(_ context.Context, in computerstore.ListRequest) (*computerstore.ListResponse, error) {
	w.calls++
	if w.after != nil {
		w.after()
	}
	return &computerstore.ListResponse{Binding: &computerstore.DirectoryBinding{RelativePath: in.RelativePath, Root: in.Workspace.Root, ApprovedRoot: in.Workspace.ApprovedRoot, Physical: testWitness, ApprovedPhysical: testWitness}}, nil
}

// Preserve the same injected authority-change hook for discovery inspection.
func (w *computerWorkspaceFixture) Inspect(ctx context.Context, r computerstore.ListRequest) (*computerstore.DirectoryBinding, error) {
	out, err := w.List(ctx, r)
	if err != nil {
		return nil, err
	}
	return out.Binding, nil
}

func TestComputerRootListUsesCurrentSelectedOwner(t *testing.T) {
	for _, mode := range []string{"allowed", "wrong-turn", "revoked", "late-revoke", "expired", "no-list"} {
		t.Run(mode, func(t *testing.T) {
			capability := authority.List
			if mode == "no-list" {
				capability = authority.Read
			}
			route, access, current, native, clock, read := computerFixture(t, capability)
			body := wire.ComputerListRequest{OwnerId: read.OwnerId, SessionId: read.SessionId, TaskId: read.TaskId, TaskEpoch: read.TaskEpoch, ParticipantId: read.ParticipantId, TurnId: read.TurnId, Generation: read.Generation, CallId: read.CallId, WorkspaceId: read.WorkspaceId, RelativePath: "."}
			switch mode {
			case "wrong-turn":
				body.TurnId = "other"
			case "revoked":
				current.binding = nil
			case "late-revoke":
				native.after = func() { access.RevokeParticipant("participant") }
			case "expired":
				native.after = func() { clock.now = clock.now.Add(16 * time.Second) }
			}
			method := workspacerpc.RouteOf(route).Methods(wire.Context{ProfileId: "profile", BackendGeneration: "backend"}, typedCalls())["computer.workspace.list"]
			out := computerInvoke(t, method, body)
			if mode == "allowed" {
				if out.Status != "ok" || native.calls != 1 {
					t.Fatalf("list unavailable: %+v", out)
				}
			} else {
				if out.Status != "refused" {
					t.Fatalf("invalid authority disclosed listing: %+v", out)
				}
				if mode != "late-revoke" && mode != "expired" && native.calls != 0 {
					t.Fatal("invalid selected owner reached native listing")
				}
			}
		})
	}
}

func computerFixture(t *testing.T, capabilities ...authority.Capability) (*ComputerRoute, *accessrepo.Repository, *computerCurrentFixture, *computerWorkspaceFixture, *computerClockFixture, wire.ComputerReadRequest) {
	t.Helper()
	return computerFixtureWithScopes(t, false, capabilities...)
}

func computerFixtureWithScopes(t *testing.T, empty bool, capabilities ...authority.Capability) (*ComputerRoute, *accessrepo.Repository, *computerCurrentFixture, *computerWorkspaceFixture, *computerClockFixture, wire.ComputerReadRequest) {
	t.Helper()
	clock := &computerClockFixture{now: time.UnixMilli(1700000000000)}
	binding := computerpeer.TaskBinding{Identity: authority.Identity{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 9007199254740993}, ParticipantID: "participant", TurnID: "turn"}
	approval := authority.Approval{OwnerID: binding.OwnerID, ComputerID: "computer", Generation: 3, Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/disposable", Access: authority.ReadAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}}}, Capabilities: capabilities, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: clock.Now().Add(time.Hour)}
	scopes := []authority.Scope{{WorkspaceID: "work", Root: "/disposable", Mode: authority.Subtree, Access: authority.ReadAccess}}
	if empty {
		approval.Workspaces = nil
		scopes = nil
	}
	grant, err := authority.Derive(approval, authority.Admission{Identity: binding.Identity, AuthorityID: "authority", ComputerID: approval.ComputerID, ComputerGeneration: approval.Generation, Policy: authority.Policy{Workspaces: scopes, Capabilities: capabilities, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: clock.Now().Add(time.Hour)}}, clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	participant, err := authority.Create(*grant, authority.ParticipantAdmission{ParticipantID: binding.ParticipantID, Role: authority.Main, MutationOwnership: authority.NoOwnership})
	if err != nil {
		t.Fatal(err)
	}
	access := accessrepo.New()
	access.PutApproval(approval)
	access.PutParticipant(*participant)
	current := &computerCurrentFixture{binding: &binding}
	native := &computerWorkspaceFixture{}
	route, err := executionsvc.NewRoute(access, current, executionsvc.Ceiling{Participant: *participant, Approval: approval}, native, clock)
	if err != nil {
		t.Fatal(err)
	}
	body := wire.ComputerReadRequest{OwnerId: binding.OwnerID, SessionId: binding.SessionID, TaskId: binding.TaskID, TaskEpoch: "9007199254740993", ParticipantId: binding.ParticipantID, TurnId: binding.TurnID, Generation: "18446744073709551615", CallId: "call", WorkspaceId: "work", RelativePath: "note.md"}
	return route, access, current, native, clock, body
}

func computerInvoke(t *testing.T, method envelope.Method, body any) *envelope.Outcome {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	out, err := method.Handle(context.Background(), envelope.Request{RequestID: "request", Body: data})
	if err != nil {
		t.Fatal(err)
	}
	if out == nil {
		t.Fatal("missing outcome")
	}
	return out
}

// typedCalls are the calls a composed root opens on the typed contract.
func typedCalls() workspacerpc.Typed {
	typed, err := container.TypedCalls()
	if err != nil {
		panic(err)
	}
	return typed
}

func readComputerMethod(route *ComputerRoute) envelope.Method {
	return workspacerpc.RouteOf(route).Methods(wire.Context{ProfileId: "profile", BackendGeneration: "backend"}, typedCalls())["computer.workspace.read"]
}

func TestComputerRootRequiresConcreteNativeAndSelectedOwners(t *testing.T) {
	if _, err := ComputerForChat(nil, nil, executionsvc.Ceiling{}, nil); err == nil {
		t.Fatal("missing Chat owner admitted")
	}
	if _, err := ComputerForTask(nil, nil, executionsvc.Ceiling{}, nil); err == nil {
		t.Fatal("missing Task owner admitted")
	}
	_, _, _, _, _, body := computerFixture(t, authority.Read)
	var missing *ComputerRoute
	if out := computerInvoke(t, readComputerMethod(missing), body); out.Status != "refused" || out.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" {
		t.Fatalf("missing route: %+v", out)
	}
}

func TestComputerRootOperationLeaseAndExactSelectedOwner(t *testing.T) {
	route, _, current, native, _, body := computerFixture(t, authority.Read)
	for i := 0; i < 2; i++ {
		out := computerInvoke(t, readComputerMethod(route), body)
		if out.Status != "ok" {
			t.Fatalf("read: %+v", out)
		}
	}
	if native.calls != 2 || current.calls < 6 {
		t.Fatal("whole operation current-owner checks missing")
	}
	body.TurnId = "foreign-turn"
	out := computerInvoke(t, readComputerMethod(route), body)
	if out.Status != "refused" || out.Code != "AUTHORITY_TASK_MISMATCH" || native.calls != 2 {
		t.Fatal("body selected another owner")
	}
	current.binding = nil
	body.TurnId = "turn"
	out = computerInvoke(t, readComputerMethod(route), body)
	if out.Status != "refused" || native.calls != 2 {
		t.Fatal("missing current owner reactivated")
	}
}

func TestComputerRootRefusesMalformedBeforeOwnerGate(t *testing.T) {
	route, _, current, native, _, body := computerFixture(t, authority.Read)
	body.TaskEpoch = "01"
	out := computerInvoke(t, readComputerMethod(route), body)
	if out.Status != "refused" || current.calls != 0 || native.calls != 0 {
		t.Fatal("malformed request reached owning gate")
	}
}

func TestComputerRootRevocationAndFixedDeadlineWinDisclosure(t *testing.T) {
	for _, reason := range []string{"revoked", "deadline"} {
		t.Run(reason, func(t *testing.T) {
			route, access, _, native, clock, body := computerFixture(t, authority.Read)
			native.after = func() {
				if reason == "revoked" {
					access.RevokeParticipant("participant")
				} else {
					clock.now = clock.now.Add(authority.OrdinaryExecutionLifetime)
				}
			}
			out := computerInvoke(t, readComputerMethod(route), body)
			if out.Status != "refused" || len(out.Data) == 0 || native.calls != 1 {
				t.Fatalf("late admission disclosed: %+v", out)
			}
		})
	}
}

func TestComputerRootCatalogueUsesListWithoutInventingRead(t *testing.T) {
	route, _, _, native, _, read := computerFixture(t, authority.List)
	body := wire.ComputerCatalogueRequest{OwnerId: read.OwnerId, SessionId: read.SessionId, TaskId: read.TaskId, TaskEpoch: read.TaskEpoch, ParticipantId: read.ParticipantId, TurnId: read.TurnId, Generation: read.Generation, CallId: read.CallId}
	method := workspacerpc.RouteOf(route).Methods(wire.Context{ProfileId: "profile", BackendGeneration: "backend"}, typedCalls())["computer.workspace.catalogue"]
	out := computerInvoke(t, method, body)
	if out.Status != "ok" || native.calls != 2 {
		t.Fatalf("list-only catalogue unavailable: %+v", out)
	}
	out = computerInvoke(t, readComputerMethod(route), read)
	if out.Status != "refused" || out.Code != "AUTHORITY_CAPABILITY_DENIED" || native.calls != 2 {
		t.Fatal("catalogue widened read permission")
	}
}

// testWitness is the live root identity a port double reports for every
// open, so one operation's phases agree on a single physical tree.
var testWitness = port.Root{Path: "/work", Device: "1", Inode: "2"}

// Without a native workspace or the Store's owner read the Settings authority
// is unavailable before the publication is judged, so it is no publication
// refusal; a crossed receipt is one.
func TestSettingsAuthorityNeedsOwnerApprovalsAndNative(t *testing.T) {
	for _, missing := range []string{"owner approvals", "native", "receipt"} {
		t.Run(missing, func(t *testing.T) {
			root, store, _, request := settingsFixture(t)
			switch missing {
			case "owner approvals":
				root.store = store.chatComputerStore
			case "native":
				root.native = nil
			case "receipt":
				request.Publication.Fence = "2"
			}
			lease, err := root.settingsAuthority(context.Background(), request.Publication)
			var refusal *publication.Refusal
			if lease != nil || err == nil || errors.As(err, &refusal) != (missing == "receipt") {
				t.Fatal(lease, err)
			}
			if missing != "receipt" && !reflect.DeepEqual(err, workspacect.StoreUnavailable()) {
				t.Fatal(err)
			}
		})
	}
}

// A route is served only while the root is known and an admission installed
// one.
func TestComputerRootSelectsOnlyAKnownInstalledRoute(t *testing.T) {
	route, _, _, _, _, _ := computerFixture(t, authority.Read)
	root := withClaims(&ComputerIngress{})
	refused := func(step string) {
		t.Helper()
		if out, err := root.route.Selected(); out != nil || !reflect.DeepEqual(workspacerpc.RouteFailure(err), workspacect.StoreUnavailable()) {
			t.Fatal(step, out, err)
		}
	}
	refused("no route")
	root.route.Install(route)
	if out, err := root.route.Selected(); out != route || err != nil {
		t.Fatal(out, err)
	}
	root.poison()
	refused("unknown root")
}

// A route is selected under the root state lock, the one its admission installs
// it under, so a selection waits for a commit in progress.
func TestComputerRootSelectsItsRouteUnderTheStateLock(t *testing.T) {
	root := withClaims(&ComputerIngress{})
	root.mu.Lock()
	selected := make(chan struct{})
	go func() {
		_, _ = root.route.Selected()
		close(selected)
	}()
	select {
	case <-selected:
		t.Fatal("selected without the state lock")
	case <-time.After(50 * time.Millisecond):
	}
	root.mu.Unlock()
	<-selected
}

// A runtime without a root has no publication to close and says so.
func TestAbsentComputerRootRefusesItsRetirementFreeze(t *testing.T) {
	var root *ComputerIngress
	if err := root.freezeForRetirement(context.Background()); !reflect.DeepEqual(err, workspacect.StoreUnavailable()) {
		t.Fatal(err)
	}
}
