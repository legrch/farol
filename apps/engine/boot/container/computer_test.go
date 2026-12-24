package container

import (
	"context"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	chathandoff "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	chatsession "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	chatct "github.com/legrch/farol/apps/engine/modules/chat/contracts/admission"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	executionsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	operationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/operation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/filesystem"
	admissionpeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peer/admission"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	updatedesktop "github.com/legrch/farol/apps/engine/modules/release/desktop/update"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	taskct "github.com/legrch/farol/apps/engine/modules/task/contracts/admission"
	"github.com/legrch/farol/apps/engine/modules/task/desktop/delegation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/tests/support/composed"
)

// ComputerForChat takes the actual admitted handle's published facade and the
// already qualified native state owner. The immutable seal comes from its
// original admission, never decoded startup metadata or request correlation.
func ComputerForChat(store *accessrepo.Store, current *chatct.Current, seal executionsvc.Ceiling, native *filesystem.Workspace) (*connectordesktop.Route, error) {
	if err := connectordesktop.Owned(store != nil, current != nil, native != nil); err != nil {
		return nil, err
	}
	peer, err := admissionpeer.NewChat(current)
	if err != nil {
		return nil, connectordesktop.RouteFailure(err)
	}
	return connectordesktop.NewRoute(store, peer, seal, native, accessrepo.Clock{})
}

// ComputerForTask selects the exact delegated task facade once, independently
// of every desktop request. Boot keeps this route for that owner's lifetime.
func ComputerForTask(store *accessrepo.Store, current *taskct.Contract, seal executionsvc.Ceiling, native *filesystem.Workspace) (*connectordesktop.Route, error) {
	if err := connectordesktop.Owned(store != nil, current != nil, native != nil); err != nil {
		return nil, err
	}
	peer, err := admissionpeer.NewTask(current)
	if err != nil {
		return nil, connectordesktop.RouteFailure(err)
	}
	return connectordesktop.NewRoute(store, peer, seal, native, accessrepo.Clock{})
}

// Aggregate port doubles only: real Computer policy/leases and transport run,
// but no native Store, filesystem, Task/Chat journal or normal app is qualified.
type computerClockFixture struct{ now time.Time }

func (c *computerClockFixture) Now() time.Time { return c.now }

type computerWorkspaceFixture struct {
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
func typedCalls() connectordesktop.Typed {
	typed, err := openTypedCalls()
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
		native        computerstore.Workspace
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
		out, err := newComputerConnector(context.Background(), nil, "", nil, nil, nil, nil, nil)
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
	tasks := &taskArea{lifetime: ctx, owned: owned, read: delegation.ReadLaunch{HostID: "codex", TrustedTemp: t.TempDir()}}

	keptOnce(t, "session", func() (*chatsession.Service, error) { return chats.session(), nil })
	keptOnce(t, "retirement", func() (*chathandoff.Retirement, error) { return chats.retirement(), nil })
	keptOnce(t, "exchange", chats.exchange)
	keptOnce(t, "browser", chats.physical)
	owned.conversations = keptOnce(t, "conversations", chats.conversations)
	owned.ingress = keptOnce(t, "ingress", computers.ingress)
	keptOnce(t, "connector journal", computers.journal)
	owned.connector = keptOnce(t, "connector", computers.connector)
	keptOnce(t, "stop owner", func() (*connectorsvc.OriginalStopOwner, error) { return computers.stopOwner(), nil })
	keptOnce(t, "check owner", func() (*connectorsvc.ConnectionCheckOwner, error) { return computers.checkOwner(), nil })
	keptOnce(t, "stage owner", stores.stage)
	owned.mutations = keptOnce(t, "mutations", settings.mutations)
	keptOnce(t, "codex read", func() (*selection.Service, error) { return tasks.codexRead(), nil })
	releases := new(releaseArea)
	keptOnce(t, "updates", func() (*updatedesktop.Adapter, error) { return releases.updates(), nil })
}

// bindings names what each field of a composed value holds: the type behind an
// interface, the name of a function, and "" where nothing is bound. A function
// that a composition declares itself is only "its own".
func bindings(value any) map[string]string {
	out := map[string]string{}
	var visit func(prefix string, v reflect.Value)
	visit = func(prefix string, v reflect.Value) {
		for i := range v.NumField() {
			field, name := v.Field(i), prefix+v.Type().Field(i).Name
			switch field.Kind() {
			case reflect.Struct:
				visit(name+".", field)
				continue
			case reflect.Interface, reflect.Func, reflect.Pointer:
				if field.IsNil() {
					out[name] = ""
					continue
				}
			}
			switch field.Kind() {
			case reflect.Interface:
				out[name] = field.Elem().Type().String()
			case reflect.Func:
				out[name] = runtime.FuncForPC(field.Pointer()).Name()
				if strings.Contains(out[name], "/boot/container.") || strings.Contains(out[name], "/support/composed.") {
					out[name] = "its own"
				}
			default:
				out[name] = field.Type().String()
			}
		}
	}
	visit("", reflect.Indirect(reflect.ValueOf(value)))
	return out
}

// The tests that compose a Computer root themselves do it with
// tests/support/composed. It opens the typed calls, publishes the methods and
// binds the owners of the publication that this package does, and no others.
func TestTheRootThatTestsComposeBindsWhatBootBinds(t *testing.T) {
	root := withClaims(&ComputerIngress{})
	shared := composed.Root{Effects: &root.effects, Fence: &root.guard.mu, State: &root.mu, Projection: &root.approvalProjection,
		Store: func() accessrepo.Held { return root.store }, Clock: func() port.Clock { return root.clock }, Identity: root.publicationIdentity, Claim: root.claim}
	publications, err := publication.New(shared.Publication(func(*operationsvc.Service) {}))
	if err != nil {
		t.Fatal(err)
	}
	intents, err := shared.Intents(publications)
	if err != nil {
		t.Fatal(err)
	}
	typed, err := composed.TypedCalls()
	if err != nil {
		t.Fatal(err)
	}
	published, err := publishedMethods()
	if err != nil {
		t.Fatal(err)
	}
	copied, err := composed.Published()
	if err != nil || !reflect.DeepEqual(copied, published) {
		t.Errorf("published methods: boot %v, the tests %v, %v", published, copied, err)
	}
	for name, pair := range map[string][2]any{
		"typed calls": {root.typed, typed}, "publication": {root.root, publications}, "read intents": {root.intents, intents},
	} {
		if boot, tests := bindings(pair[0]), bindings(pair[1]); !reflect.DeepEqual(boot, tests) {
			t.Errorf("%s: boot binds %v, the tests %v", name, boot, tests)
		}
	}
}
