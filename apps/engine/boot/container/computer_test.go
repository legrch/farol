package container

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	chathandoff "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	chatsession "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/exchange"
	chatrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/result"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/stop"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	custodysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	settingssvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/filesystem"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/infra/launch"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/tests/support/workspacefixture"
)

// Aggregate port doubles only: real Computer policy/leases and transport run,
// but no native Store, filesystem, Task/Chat journal or normal app is qualified.
type computerClockFixture struct{ now time.Time }

func (c *computerClockFixture) Now() time.Time { return c.now }

// typedCalls are the calls a composed root opens on the typed contract.
func typedCalls() workspacerpc.Typed {
	typed, err := TypedCalls()
	if err != nil {
		panic(err)
	}
	return typed
}

// Composition refuses a missing concrete owner with the one unavailable
// refusal, never with another owner's failure.
func TestComputerCompositionRefusesMissingOwnersExactly(t *testing.T) {
	store := &accessrepo.Store{}
	peer := wire.Context{ProfileId: "profile", BackendGeneration: "backend"}
	service, doubles := &chatlifecycle.Service{}, &workspacefixture.Workspace{}
	routes := map[string]func() (bool, error){}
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
	for name, compose := range routes {
		if composed, err := compose(); composed || !reflect.DeepEqual(err, workspacect.StoreUnavailable()) {
			t.Error(name, composed, err)
		}
	}
	ingress, err := newComputerIngress(store, service, doubles, peer, "owner", "computer")
	if err != nil || ingress == nil {
		t.Fatal("complete owners refused", err)
	}
	if clock := ingress.held.Clock(); clock != (accessrepo.Clock{}) {
		t.Fatalf("a root without a clock reads %T", clock)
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
	owned := &container{profile: &profile.Qualified{}, chats: chatOwners{lifecycle: &chatlifecycle.Service{}}, computers: computerOwners{store: &accessrepo.Store{}, mutationStore: &mutationrepo.Repository{}}}
	stores := &storageArea{launch: launch, owned: owned}
	chats := &chatArea{lifetime: ctx, launch: launch, scope: journal.Scope{ProfileID: peer.ProfileId, BackendGeneration: peer.BackendGeneration}, peer: peer, stores: stores, owned: owned}
	computers := &computerArea{lifetime: ctx, buildID: "build", launch: launch, peer: peer, stores: stores, owned: owned, files: &filesystem.Policies{}}
	settings := &settingsArea{lifetime: ctx, launch: launch, peer: peer, stores: stores, computers: computers, owned: owned}
	tasks := &taskArea{lifetime: ctx, owned: owned, read: tasklaunch.Read{HostID: "codex", TrustedTemp: t.TempDir()}}

	keptOnce(t, "session", func() (*chatsession.Service, error) { return chats.session(), nil })
	keptOnce(t, "retirement", func() (*chathandoff.Retirement, error) { return chats.retirement(), nil })
	keptOnce(t, "exchange", chats.exchange)
	keptOnce(t, "browser", chats.physical)
	owned.chat().conversations = keptOnce(t, "conversations", chats.conversations)
	owned.computer().ingress = keptOnce(t, "ingress", computers.ingress)
	keptOnce(t, "connector journal", computers.journal)
	owned.computer().connector = keptOnce(t, "connector", computers.connector)
	keptOnce(t, "stop owner", func() (*stop.Capability, error) { return computers.stopOwner(), nil })
	facts, slot := newAdmissions()
	run := &container{buildID: "build"}
	run.computer().ingress, run.computer().store, run.computer().connector = owned.computer().ingress, owned.computer().store, owned.computer().connector
	run.computer().desktopFacts, run.computer().slot = facts, slot
	run.computer().custody = new(custodysvc.Service)
	area := newAuthority(run, t.TempDir(), t.TempDir(), new(settingssvc.Service), nil)
	area.compose()
	keptOnce(t, "stage owner", stores.stage)
	owned.computer().mutations = keptOnce(t, "mutations", settings.mutations)
	keptOnce(t, "codex read", func() (*selection.Service, error) { return tasks.codexRead(), nil })
}

func TestStartupChecksOnlyTheOwnersRequiredForThisLaunch(t *testing.T) {
	run := container{profile: new(profile.Qualified), chats: chatOwners{journal: new(chatrepo.Repository), browser: new(exchange.Exchange), results: new(result.Native), lifecycle: new(chatlifecycle.Service), conversations: new(ChatIngress), tabs: new(registry.Service)}, computers: computerOwners{store: new(accessrepo.Store), ingress: new(ComputerIngress), connector: new(Connector)}}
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
	run.computer().connector = nil
	if err := run.required(NativeLaunch{}); err == nil || !strings.Contains(err.Error(), "connector") {
		t.Fatal(err)
	}
}
