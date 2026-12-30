package container

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	authoritysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	hostservice "github.com/legrch/farol/apps/engine/modules/computer/app/services/host"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	settingssvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	folderrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/folder"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/tests/support/files"
)

// Real root/application/contract with controlled authority and native ports.
// No Chat service, participants, native filesystem or provider is constructed.
type settingsStoreFixture struct {
	*chatComputerStore
	after func()
}

func (s *settingsStoreFixture) WithOwnerApproval(ctx context.Context, inspect func(accessrepo.Status, *authority.Approval) error) error {
	a := s.approval.Clone()
	err := inspect(accessrepo.Status{Revision: s.revision, Generation: a.Generation, ApprovalPresent: true}, &a)
	if s.after != nil {
		s.after()
	}
	return err
}

type settingsNativeFixture struct {
	files.Unasked
	calls    int
	writable bool
	after    func()
}

func (*settingsNativeFixture) Read(context.Context, computerstore.ReadRequest) (*computerstore.ReadResponse, error) {
	return nil, errors.New("unexpected read")
}

func (n *settingsNativeFixture) List(_ context.Context, request computerstore.ListRequest) (*computerstore.ListResponse, error) {
	n.calls++
	if n.after != nil {
		n.after()
	}
	return &computerstore.ListResponse{Binding: &computerstore.DirectoryBinding{Root: request.Workspace.Root, ApprovedRoot: request.Workspace.ApprovedRoot, RelativePath: request.RelativePath, Physical: testWitness, ApprovedPhysical: testWitness}, Entries: []string{"note.md", "folder/"}}, nil
}

// The inspection of a root also reads its Git layout; this folder has none.
func (n *settingsNativeFixture) GitMetadata(context.Context, port.Root, bool) (*authority.GitMetadata, error) {
	return nil, nil
}

func (n *settingsNativeFixture) Inspect(_ context.Context, request computerstore.ListRequest) (*computerstore.DirectoryBinding, error) {
	n.calls++
	if n.after != nil {
		n.after()
	}
	return &computerstore.DirectoryBinding{Root: request.Workspace.Root, ApprovedRoot: request.Workspace.ApprovedRoot, RelativePath: request.RelativePath, Physical: testWitness, ApprovedPhysical: testWitness, WritableByOthers: n.writable}, nil
}

func settingsFixture(t *testing.T) (*ComputerIngress, *settingsStoreFixture, *settingsNativeFixture, wire.ComputerSettingsListRequest) {
	t.Helper()
	clock := &computerClockFixture{now: time.UnixMilli(1900000000000)}
	a := authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 3,
		Workspaces:   []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/disposable", Access: authority.ReadAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}}},
		Capabilities: []authority.Capability{authority.List}, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: clock.Now().Add(time.Hour)}
	store := &settingsStoreFixture{chatComputerStore: &chatComputerStore{Repository: accessrepo.New(), approval: a.Clone(), clock: clock, revision: 4}}
	native := &settingsNativeFixture{}
	publication := wire.ComputerAuthorityPublication{Fence: "1", StoreRevision: "4", SettingsRevision: "8", Generation: "3", ApprovalDigest: strings.Repeat("a", 64), PublishOperationId: "publication"}
	root := withKnown(withClaims(&ComputerIngress{store: store, native: native, clock: clock, ownerID: "owner", computerID: "computer", peer: wire.Context{ProfileId: "profile", BackendGeneration: "backend"}}), publication, a.Clone())
	if _, err := root.rootState().Withdraw(); err != nil {
		t.Fatal(err)
	}
	return root, store, native, wire.ComputerSettingsListRequest{Publication: publication, WorkspaceId: "work", RelativePath: "."}
}

const (
	writtenComputer = "00000000-0000-4000-8000-000000000001"
	writtenFolder   = "00000000-0000-4000-8000-000000000002"
)

// checkedDocument approves reading one verified folder.
func checkedDocument(t *testing.T) *document.Object {
	t.Helper()
	first, err := document.Default(writtenComputer)
	if err != nil {
		t.Fatal(err)
	}
	decode := func(text string) any {
		value, err := document.Decode([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	build := strings.Repeat("c", 64)
	folder := decode(`{"workspaceId":"` + writtenFolder + `","root":"/a","label":"A","access":"read","excludedPaths":[],"rootIdentity":{"device":"1","inode":"2"},"accessCheck":{"buildId":"` + build +
		`","computerGeneration":1,"verifiedAt":"2026-10-04T09:00:00.000Z","rootIdentity":{"device":"1","inode":"2"}}}`)
	proof := decode(`{"profile":"readonly-computer/1","configRevision":1,"workspaceId":"` + writtenFolder +
		`","runtimeGeneration":"r","buildId":"` + build + `","protocol":"p","verifiedAt":"2026-10-04T09:00:00.000Z"}`)
	d, err := document.Parse(first.With("computer.workspaces", []any{folder}).With("setup.computer.configured", true).
		With("setup.computer.reachable", "reachable").With("setup.computer.verified", proof))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// writtenRoot is a private directory and a composed ingress of the computer the
// documents name, over a real access Store.
func writtenRoot(t *testing.T) (*ComputerIngress, *accessrepo.Store, func(string) string, *chatComputerFixture) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	directory := func(name string) string {
		path := filepath.Join(root, name)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	store, err := accessrepo.Create(directory("computer"), accessrepo.Binding{ProfileID: "profile", OwnerID: "owner-desktop", ComputerID: writtenComputer}, accessrepo.Clock{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	chat := newChatComputerFixture(t)
	ingress, err := newComputerIngress(store, chat.service, &computerWorkspaceFixture{}, wire.Context{ProfileId: "profile", BackendGeneration: "backend"}, "owner-desktop", writtenComputer)
	if err != nil {
		t.Fatal(err)
	}
	return ingress, store, directory, chat
}

// unconnected is the owner of the authority over a connector that neither runs
// nor starts.
var unconnected = authoritysvc.Reservation{Authority: authoritysvc.New(authoritysvc.Dependencies{Connector: idleConnector{}})}

type idleConnector struct{ capability.ExecutionConnector }

func (idleConnector) Running() bool { return false }

func (idleConnector) Starting() bool { return false }

// The composed writer's withdrawal lets the admission under way finish: while
// the effects gate is held, a publication of the settings leaves the fence
// where it is.
func TestStartedDocumentWithdrawalWaitsForTheAdmission(t *testing.T) {
	ctx := context.Background()
	ingress, store, directory, _ := writtenRoot(t)
	runtime := &nativeRuntime{owners: owners{connector: &Connector{}}}
	runtime.ingress, runtime.store, runtime.reserving = ingress, store, unconnected
	area := &settingsArea{launch: NativeLaunch{ComputerID: writtenComputer, SettingsMutations: true}, stores: &storageArea{buildID: strings.Repeat("c", 64)}}
	if err := runtime.startDocument(ctx, area, directory("state")); err != nil {
		t.Fatal(err)
	}
	publish := func(operation string) {
		out, err := settingsMethods(t, runtime.settings, runtime.settingsClaim)["computer.settings.document.publish"].Handle(ctx, envelope.Request{OperationID: operation, Body: json.RawMessage(`{}`)})
		if err != nil || out == nil || out.Status != "ok" || !strings.Contains(string(out.Data), `"status":"done"`) {
			t.Error("publication", out, err)
		}
	}
	publish("first-publication")
	fence := ingress.rootState().Revision()
	done := make(chan struct{})
	ingress.held.Effects.Lock()
	go func() {
		defer close(done)
		publish("crossing-publication")
	}()
	select {
	case <-done:
		t.Error("published while the gate was held")
	case <-time.After(100 * time.Millisecond):
	}
	held := ingress.rootState().Revision()
	ingress.held.Effects.Unlock()
	<-done
	if held != fence || ingress.rootState().Revision() == fence {
		t.Fatal("withdrawn across the admission", fence, held)
	}
}

// A Quit still writes the settings after the root closed: the document spends its
// operation IDs in a set of its own.
func TestTheSettingsAreServedAfterTheRootClosed(t *testing.T) {
	ctx := context.Background()
	ingress, store, directory, _ := writtenRoot(t)
	runtime := &nativeRuntime{owners: owners{connector: &Connector{}}}
	runtime.ingress, runtime.store, runtime.reserving = ingress, store, unconnected
	runtime.desktopFacts = hostservice.New(hostservice.Dependencies{})
	area := &settingsArea{launch: NativeLaunch{ComputerID: writtenComputer, SettingsMutations: true}, stores: &storageArea{buildID: strings.Repeat("c", 64)}}
	if err := runtime.startDocument(ctx, area, directory("state")); err != nil {
		t.Fatal(err)
	}
	if _, err := ingress.root.Poison(ctx, publication.PoisonCommand{}); err != nil {
		t.Fatal(err)
	}
	if ingress.claim("root") == nil {
		t.Fatal("the closed root still claims")
	}
	methods := settingsMethods(t, runtime.settings, runtime.settingsClaim)
	for method, body := range map[string]string{
		"change":  `{"kind":"visitStep","now":"","input":"{\"step\":\"chatgpt\"}"}`,
		"publish": `{}`,
	} {
		request := envelope.Request{OperationID: "quit-" + method, Body: json.RawMessage(body)}
		out, err := methods["computer.settings.document."+method].Handle(ctx, request)
		var answer wire.SettingsDocumentAnswer
		if err != nil || out.Status != "ok" || json.Unmarshal(out.Data, &answer) != nil || answer.State.Document == nil || method == "change" && answer.Status != "done" {
			t.Fatal(method, out, err)
		}
		if out, err := methods["computer.settings.document."+method].Handle(ctx, request); err != nil || out.Code != "settings_document_repeated" {
			t.Fatal("repeated", method, out, err)
		}
	}
	if shown := shownState(t, methods); shown.Document == nil {
		t.Fatal(shown)
	}
}

// settingsMethods are the settings methods over owner as boot opens them.
func settingsMethods(t *testing.T, owner *settingssvc.Service, claim func(string) error) map[string]envelope.Method {
	t.Helper()
	methods, err := invocation.Open(bind.Settings(owner, claim))
	if err != nil {
		t.Fatal(err)
	}
	return methods
}

// shownState is what the window is shown now.
func shownState(t *testing.T, methods map[string]envelope.Method) wire.SettingsDocumentState {
	t.Helper()
	body := fmt.Sprintf(`{"after":"0","deadlineMillis":"%d"}`, time.Now().Add(time.Second).UnixMilli())
	out, err := methods["computer.settings.document.next"].Handle(context.Background(), envelope.Request{Body: json.RawMessage(body)})
	if err != nil || out.Status != "ok" {
		t.Fatal(out, err)
	}
	var state wire.SettingsDocumentState
	if err := json.Unmarshal(out.Data, &state); err != nil {
		t.Fatal(err)
	}
	return state
}

// An established profile whose document is gone is not a first run: nothing is
// written or published, at this start or the next.
func TestAnEstablishedProfileWithoutItsDocumentIsNotGivenADefault(t *testing.T) {
	ctx := context.Background()
	ingress, store, directory, _ := writtenRoot(t)
	state := directory("state")
	files, err := settingsrepo.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := files.Save(checkedDocument(t), repo.DocumentFence{}); err != nil {
		t.Fatal(err)
	}
	area := &settingsArea{launch: NativeLaunch{ComputerID: writtenComputer, SettingsMutations: true}, stores: &storageArea{buildID: strings.Repeat("c", 64)}}
	start := func() *nativeRuntime {
		t.Helper()
		runtime := &nativeRuntime{owners: owners{connector: &Connector{}}}
		runtime.ingress, runtime.store, runtime.reserving = ingress, store, unconnected
		if err := runtime.startDocument(ctx, area, state); err != nil {
			t.Fatal(err)
		}
		return runtime
	}
	call := func(runtime *nativeRuntime, operation string) wire.SettingsDocumentAnswer {
		t.Helper()
		out, err := settingsMethods(t, runtime.settings, runtime.settingsClaim)["computer.settings.document.publish"].Handle(ctx, envelope.Request{OperationID: operation, Body: json.RawMessage(`{}`)})
		if err != nil || out.Status != "ok" {
			t.Fatal(out, err)
		}
		var answer wire.SettingsDocumentAnswer
		if err := json.Unmarshal(out.Data, &answer); err != nil {
			t.Fatal(err)
		}
		return answer
	}
	if answer := call(start(), "publish-established"); answer.Status != "done" {
		t.Fatal(answer.Status, answer.Code)
	}
	before, err := store.Status(ctx)
	if err != nil || before.Generation == 0 {
		t.Fatal("no approval was published", before, err)
	}
	saved := filepath.Join(state, "config.json")
	if err := os.Remove(saved); err != nil {
		t.Fatal(err)
	}
	for _, operation := range []string{"publish-lost", "publish-lost-again"} {
		answer := call(start(), operation)
		if answer.Status == "done" || answer.State.Document != nil || answer.State.Error == nil || *answer.State.Error != "SETTINGS_READ_FAILED" {
			t.Fatal("served over a lost document", answer.Status)
		}
		if _, err := os.Lstat(saved); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("a default was written", err)
		}
		if after, err := store.Status(ctx); err != nil || after != before {
			t.Fatal("the store moved", before, after, err)
		}
	}
}

// owedApproval is a native runtime with one published folder and a write that
// the disk refused after the approval was withdrawn for it.
func owedApproval(t *testing.T) (*nativeRuntime, *settingssvc.Service) {
	t.Helper()
	ctx := context.Background()
	launch, runtime := retirementStorageFixtureAs(t, true, false, "owner-desktop", false, func(l *NativeLaunch) { l.StateDirectory = launchState(t) })
	prepareNativeLaunch(t, runtime, "1")
	// The authority is refused until the desktop said what only it knows.
	offered, err := runtime.Methods()
	if err != nil {
		t.Fatal(err)
	}
	pushed, err := offered["computer.desktop.facts"].Handle(ctx, envelope.Request{OperationID: "facts",
		Body: []byte(`{"counter":"1","quit":false,"configuring":false,"fresh":false}`)})
	if err != nil || pushed.Status != "ok" {
		t.Fatal(pushed, err)
	}
	writer := runtime.settings
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	identity, err := folderrepo.Roots{}.Identity(folder)
	if err != nil {
		t.Fatal(err)
	}
	const id = "00000000-0000-4000-8000-000000000003"
	added := (settingssvc.Folders{Settings: writer}).Add(ctx, settings.AddCommand{WorkspaceID: id, Root: folder, Label: "Work", Home: "/nonexistent-home",
		Access: authority.ReadAccess, RootIdentity: &identity})
	shown, err := writer.Snapshot(ctx, settingssvc.SnapshotQuery{})
	if err != nil || added.Status != connector.RecordDone || shown.Served.Kind != "granted" {
		t.Fatal("not published", added.Status, added.Code, shown, err)
	}
	write, err := (settingssvc.Changes{Settings: writer}).Applied(authority.Change{Kind: "access", Input: []byte(`{"workspaceId":"` + id + `","access":"write"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(launch.StateDirectory, 0o500); err != nil {
		t.Fatal(err)
	}
	refused, err := write(ctx)
	if err := os.Chmod(launch.StateDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	shown, err = writer.Snapshot(ctx, settingssvc.SnapshotQuery{})
	if err != nil || refused.Status != connector.RecordRefused || shown.Served.Kind != "none" {
		t.Fatal("not withdrawn", refused.Status, refused.Code, shown, err)
	}
	return runtime, writer
}

// Retirement closes the publication before it quiets the document. An owed
// approval must not be tried in between: a publication that is refused there
// would lose the writer. The window's asking over the real engine is
// tests/engine's.
func TestNativeRetirementPublishesNoOwedApproval(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes past the folder's mode")
	}
	ctx := context.Background()
	runtime, writer := owedApproval(t)
	if err := runtime.closeOwnWork(); err != nil {
		t.Fatal(err)
	}
	restored, err := writer.Restore(ctx, settingssvc.RestoreCommand{})
	if err != nil {
		t.Fatal(err)
	}
	if !restored.Owed || restored.Served.Kind != "none" {
		t.Fatal("tried in the gap of a retirement", restored.Status, restored.Code, restored.Served.Kind, restored.Owed)
	}
}
