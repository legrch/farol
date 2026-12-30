package container

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	chathandoff "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	chatsession "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	chatct "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/admission"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/exchange"
	chatrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/result"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	custodysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	executionsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	settingssvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	stopsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/stop"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	connectorrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/filesystem"
	admissionpeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/admission"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	rootinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/root"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	taskct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/admission"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/infra/launch"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/tests/support/files"
)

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

// typedCalls are the calls a composed root opens on the typed contract.
func typedCalls() workspacerpc.Typed {
	typed, err := TypedCalls()
	if err != nil {
		panic(err)
	}
	return typed
}

// testWitness is the live root identity a port double reports for every
// open, so one operation's phases agree on a single physical tree.
var testWitness = port.Root{Path: "/work", Device: "1", Inode: "2"}

// Composition refuses a missing concrete owner with the one unavailable
// refusal, never with another owner's failure.
func TestComputerCompositionRefusesMissingOwnersExactly(t *testing.T) {
	store, native := &accessrepo.Store{}, &filesystem.Workspace{}
	chat, task := &chatct.Current{}, &taskct.Contract{}
	peer := wire.Context{ProfileId: "profile", BackendGeneration: "backend"}
	service, doubles := &chatlifecycle.Service{}, &computerWorkspaceFixture{}
	routes := map[string]func() (bool, error){
		"chat store": func() (bool, error) {
			out, err := ComputerForChat(nil, chat, executionsvc.Ceiling{}, native)
			return out != nil, err
		},
		"chat current": func() (bool, error) {
			out, err := ComputerForChat(store, nil, executionsvc.Ceiling{}, native)
			return out != nil, err
		},
		"chat native": func() (bool, error) {
			out, err := ComputerForChat(store, chat, executionsvc.Ceiling{}, nil)
			return out != nil, err
		},
		"task store": func() (bool, error) {
			out, err := ComputerForTask(nil, task, executionsvc.Ceiling{}, native)
			return out != nil, err
		},
		"task current": func() (bool, error) {
			out, err := ComputerForTask(store, nil, executionsvc.Ceiling{}, native)
			return out != nil, err
		},
		"task native": func() (bool, error) {
			out, err := ComputerForTask(store, task, executionsvc.Ceiling{}, nil)
			return out != nil, err
		},
	}
	for name, compose := range map[string]struct {
		store         *accessrepo.Store
		chat          *chatlifecycle.Service
		native        computerstore.Files
		owner, device string
		peer          wire.Context
	}{
		"ingress chat":     {store, nil, doubles, "owner", "computer", peer},
		"ingress store":    {nil, service, doubles, "owner", "computer", peer},
		"ingress native":   {store, service, nil, "owner", "computer", peer},
		"ingress owner":    {store, service, doubles, "", "computer", peer},
		"ingress computer": {store, service, doubles, "owner", "", peer},
		"ingress peer":     {store, service, doubles, "owner", "computer", wire.Context{ProfileId: "profile"}},
	} {
		routes[name] = func() (bool, error) {
			out, err := newComputerIngress(compose.store, compose.chat, compose.native, compose.peer, compose.owner, compose.device)
			return out != nil, err
		}
	}
	routes["connector root"] = func() (bool, error) {
		out, err := ComputerConnector(context.Background(), rootinfra.Root{}, nil, workspacerpc.Typed{}, nil, nil, nil, nil, nil, "", nil, nil, nil, nil, nil)
		return out != nil, err
	}
	for name, compose := range routes {
		if composed, err := compose(); composed || !reflect.DeepEqual(err, workspacect.StoreUnavailable()) {
			t.Error(name, composed, err)
		}
	}
	ingress, err := newComputerIngress(store, service, doubles, peer, "owner", "computer")
	if err != nil || ingress == nil {
		t.Fatal("complete owners refused", err)
	}
	if clock := ingress.publicationClock(); clock != (accessrepo.Clock{}) {
		t.Fatalf("a root without a clock reads %T", clock)
	}
	selected := &computerClockFixture{}
	ingress.clock = selected
	if ingress.publicationClock() != port.Clock(selected) {
		t.Fatal("the selected clock was not read")
	}
}

// keptOnce requires a getter to build its component once and hand the same one
// out again.
func keptOnce[T comparable](t *testing.T, name string, get func() (T, error)) T {
	t.Helper()
	first, err := get()
	second, again := get()
	var absent T
	if err != nil || again != nil || first == absent || first != second {
		t.Errorf("%s: %v %v %v %v", name, first, second, err, again)
	}
	return first
}

// Every getter of serve's areas builds its component once. The owners under
// them are empty ones: a getter only wires, so it opens none of them.
func TestServeAreaGettersKeepOneComponent(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	peer := wire.Context{ProfileId: "profile", BackendGeneration: "backend"}
	launch := NativeLaunch{OwnerID: "owner", ComputerID: "computer"}
	owned := &owners{profile: &profile.Qualified{}, store: &accessrepo.Store{}, chat: &chatlifecycle.Service{}, mutationStore: &mutationrepo.Repository{}}
	stores := &storageArea{launch: launch, owned: owned}
	chats := &chatArea{lifetime: ctx, launch: launch, scope: journal.Scope{ProfileID: peer.ProfileId, BackendGeneration: peer.BackendGeneration}, peer: peer, stores: stores, owned: owned}
	computers := &computerArea{lifetime: ctx, buildID: "build", launch: launch, peer: peer, stores: stores, owned: owned, files: &filesystem.Policies{}}
	settings := &settingsArea{lifetime: ctx, launch: launch, peer: peer, stores: stores, computers: computers, owned: owned}
	tasks := &taskArea{lifetime: ctx, owned: owned, read: tasklaunch.Read{HostID: "codex", TrustedTemp: t.TempDir()}}

	keptOnce(t, "session", func() (*chatsession.Service, error) { return chats.session(), nil })
	keptOnce(t, "retirement", func() (*chathandoff.Retirement, error) { return chats.retirement(), nil })
	keptOnce(t, "exchange", chats.exchange)
	keptOnce(t, "browser", chats.physical)
	owned.conversations = keptOnce(t, "conversations", chats.conversations)
	owned.ingress = keptOnce(t, "ingress", computers.ingress)
	keptOnce(t, "connector journal", computers.journal)
	owned.connector = keptOnce(t, "connector", computers.connector)
	keptOnce(t, "stop owner", func() (*stopsvc.Owner, error) { return computers.stopOwner(), nil })
	facts, slot := newAdmissions()
	run := &nativeRuntime{buildID: "build"}
	run.ingress, run.store, run.connector = owned.ingress, owned.store, owned.connector
	run.desktopFacts, run.slot = facts, slot
	run.custody = new(custodysvc.Service)
	area := newAuthority(run, t.TempDir(), t.TempDir(), new(settingssvc.Service), nil)
	area.compose()
	keptOnce(t, "stage owner", stores.stage)
	owned.mutations = keptOnce(t, "mutations", settings.mutations)
	keptOnce(t, "codex read", func() (*selection.Service, error) { return tasks.codexRead(), nil })
}

func TestStartupChecksOnlyTheOwnersRequiredForThisLaunch(t *testing.T) {
	run := owners{
		profile: new(profile.Qualified), store: new(accessrepo.Store), journal: new(chatrepo.Repository),
		browser: new(exchange.Exchange), results: new(result.Native), chat: new(chatlifecycle.Service),
		conversations: new(ChatIngress), ingress: new(ComputerIngress), connector: new(Connector),
		liveTasks: new(registry.Service),
	}
	if err := run.required(NativeLaunch{}); err != nil {
		t.Fatal(err)
	}
	for name, launch := range map[string]NativeLaunch{
		"settings writer": {StateDirectory: "/state"},
		"fresh session":   {StartupMode: "fresh"},
		"selected read":   {CodexRead: new(tasklaunch.Read)},
		"mutation owner":  {SettingsMutations: true},
	} {
		if err := run.required(launch); err == nil || !strings.Contains(err.Error(), name) {
			t.Fatal(name, err)
		}
	}
	run.connector = nil
	if err := run.required(NativeLaunch{}); err == nil || !strings.Contains(err.Error(), "connector") {
		t.Fatal(err)
	}
}
