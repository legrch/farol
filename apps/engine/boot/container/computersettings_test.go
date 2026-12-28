package container

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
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
	authoritydesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/authority"
	connectordesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/connector"
	policydesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/policy"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	folderrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/folder"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	settingsrpc "github.com/legrch/farol/apps/engine/modules/computer/rpc/settings"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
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
func (n *settingsNativeFixture) GitMetadata(context.Context, port.Root, bool) (*computerstore.GitMetadata, error) {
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

// unreadable is the real settings file with readings that a test makes fail.
type unreadable struct {
	*settingsrepo.File
	fail int
}

func (u *unreadable) Load() (*document.Object, error) {
	if u.fail > 0 {
		u.fail--
		return nil, errors.New("controlled read failure")
	}
	return u.File.Load()
}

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
var unconnected = authoritydesktop.Reservation{Authority: authoritysvc.New(authoritysvc.Dependencies{Connector: idleConnector{}})}

type idleConnector struct{ capability.ExecutionConnector }

func (idleConnector) Running() bool { return false }

func (idleConnector) Starting() bool { return false }

// The composed writer's withdrawal lets the admission under way finish: while
// the effects gate is held, a publication of the settings leaves the fence
// where it is.
func TestStartedDocumentWithdrawalWaitsForTheAdmission(t *testing.T) {
	ctx := context.Background()
	ingress, store, directory, _ := writtenRoot(t)
	runtime := &nativeRuntime{}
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

// A narrowing is written and never read back. Until the file is read again no
// approval is published or shown as served and no chat read is admitted; after
// it the narrowed document is the one served. The file, the access Store, the
// publication owner and the wire methods are the composed ones; only the
// readings of the file fail.
func TestANarrowingNeverReadBackServesNothingOlder(t *testing.T) {
	ctx := context.Background()
	ingress, store, directory, _ := writtenRoot(t)
	opened, err := settingsrepo.Open(directory("state"))
	if err != nil {
		t.Fatal(err)
	}
	files := &unreadable{File: opened}
	if _, err := files.Save(checkedDocument(t), repo.DocumentFence{}); err != nil {
		t.Fatal(err)
	}
	tasks, models := taskReaders()
	writer := settingssvc.New(settingssvc.Dependencies{Documents: files, History: store, Tasks: tasks, Models: models, NewID: func() string { return writtenComputer }, Delivery: true, WithTimeout: context.WithTimeout, Publication: unconnected.HoldPublication})
	if out, err := writer.Initialize(ctx, settingssvc.InitializeCommand{}); err != nil || out.Status != settingssvc.Done {
		t.Fatal(out, err)
	}
	served := &policydesktop.Authority{Deactivate: ingress.publisher().DeactivateAfterAdmission, Publish: ingress.publisher().Approved, NewID: envelope.NewID, Now: time.Now}
	if out, err := writer.Attach(ctx, settingssvc.AttachCommand{Authority: served}); err != nil || out.Status != settingssvc.Done {
		t.Fatal(out, err)
	}
	methods := settingsMethods(t, writer, settingsrpc.Claims())
	// answer is one publication asked over the wire, window what the window is
	// shown after it.
	operations := 0
	publish := func() (status string) {
		operations++
		out, err := methods["computer.settings.document.publish"].Handle(ctx, envelope.Request{OperationID: fmt.Sprintf("publish-%d", operations), Body: json.RawMessage(`{}`)})
		if err != nil || out.Status != "ok" {
			t.Fatal(out, err)
		}
		var answer wire.SettingsDocumentAnswer
		if err := json.Unmarshal(out.Data, &answer); err != nil {
			t.Fatal(err)
		}
		return answer.Status
	}
	window := func() wire.SettingsDocumentState { return shownState(t, methods) }
	excluded := func() []string {
		var paths []string
		if err := store.WithOwnerApproval(ctx, func(_ accessrepo.Status, approval *authority.Approval) error {
			for _, e := range approval.ExcludedPaths {
				paths = append(paths, e.Path)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return paths
	}
	reads := 0
	read := func(receipt wire.ComputerAuthorityPublication) error {
		reads++
		id := fmt.Sprint(reads)
		_, err := ingress.Admit(ctx, "read-"+id, readIntentAdmission{Publication: receipt, SessionId: "session-" + id, TaskId: "task-" + id, TurnId: "turn-" + id, WorkspaceIds: []string{writtenFolder}})
		return err
	}
	if publish() != "done" {
		t.Fatal("the approval before the narrowing was not published")
	}
	before := window()
	if before.Served != "granted" || before.Publication == nil || len(excluded()) != 0 {
		t.Fatal("served before the narrowing", before.Served, excluded())
	}

	// The narrowing: its write lands and both readings after it fail.
	files.fail = 2
	// It is an exclusion of a path, as the owner of the authority makes it.
	narrow, err := settingssvc.Changes{Settings: writer}.Applied(capability.AuthorityChange{Kind: "exclude", Now: "2026-10-04T09:00:00.000Z",
		Input: []byte(`{"workspaceId":"` + writtenFolder + `","excludedPaths":["/a/b"]}`)})
	if err != nil {
		t.Fatal(err)
	}
	narrowed, err := narrow(ctx)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := opened.Load()
	if err != nil || narrowed.Status != capability.RecordUnknown || !strings.Contains(string(document.Compact(saved)), `"/a/b"`) {
		t.Fatal("the narrowing did not reach the file unread", narrowed.Status, narrowed.Code, err)
	}
	// The window is shown the document from before it, served by nothing.
	if shown := window(); strings.Contains(shownText(t, shown.Document), `"/a/b"`) || shown.Served != "none" || shown.Publication != nil {
		t.Fatal("shown after the narrowing", shown.Served)
	}

	// While the file cannot be read, nothing older comes back.
	for range 2 {
		files.fail = 1
		if status := publish(); status != "refused" {
			t.Fatal("publication over a file never read back", status)
		}
		state := window()
		if state.Served != "none" || state.Publication != nil {
			t.Fatal("older rights shown as served", state.Served, state.Publication)
		}
		if err := read(*before.Publication); err == nil || !strings.Contains(err.Error(), "COMPUTER_ADMISSION_REFUSED") {
			t.Fatal("chat read over the older publication", err)
		}
		if ingress.rootState().Active() {
			t.Fatal("an approval is active")
		}
	}

	// Once the file reads, the narrowed document is the one served.
	if publish() != "done" {
		t.Fatal("the narrowed document was not published")
	}
	after := window()
	if after.Served != "granted" || after.Publication == nil || after.Publication.ApprovalDigest == before.Publication.ApprovalDigest ||
		!slices.Equal(excluded(), []string{"/a/b"}) || !strings.Contains(shownText(t, after.Document), `"/a/b"`) {
		t.Fatal("served after the reading", after.Served, excluded())
	}
	if err := read(*after.Publication); err != nil {
		t.Fatal("chat read over the narrowed approval", err)
	}
}

// While the removal of a folder waits for the admission that claimed, nothing
// is served: a Settings read under way, a connector guard and a renewal are
// refused at once. The admission settles and is not unknown, and the next
// publication serves again. The writer, the file, the access Store and the
// publication owner are the composed ones.
func TestARemovedFolderEndsAReadUnderWayAtOnce(t *testing.T) {
	ctx := context.Background()
	ingress, store, directory, chat := writtenRoot(t)
	files, err := settingsrepo.Open(directory("state"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := files.Save(checkedDocument(t), repo.DocumentFence{}); err != nil {
		t.Fatal(err)
	}
	tasks, models := taskReaders()
	writer := settingssvc.New(settingssvc.Dependencies{Documents: files, History: store, Tasks: tasks, Models: models, NewID: func() string { return writtenComputer }, Delivery: true, WithTimeout: context.WithTimeout, Publication: unconnected.HoldPublication})
	if out, err := writer.Initialize(ctx, settingssvc.InitializeCommand{}); err != nil || out.Status != settingssvc.Done {
		t.Fatal(out, err)
	}
	served := &policydesktop.Authority{Deactivate: ingress.publisher().DeactivateAfterAdmission, Publish: ingress.publisher().Approved, NewID: envelope.NewID, Now: time.Now}
	if out, err := writer.Attach(ctx, settingssvc.AttachCommand{Authority: served}); err != nil || out.Status != settingssvc.Done {
		t.Fatal(out, err)
	}
	methods := settingsMethods(t, writer, settingsrpc.Claims())
	ask := func(method, operation string, body []byte) wire.SettingsDocumentAnswer {
		out, err := methods["computer.settings.document."+method].Handle(ctx, envelope.Request{OperationID: operation, Body: body})
		var answer wire.SettingsDocumentAnswer
		if err != nil || out == nil || out.Status != "ok" || json.Unmarshal(out.Data, &answer) != nil {
			t.Error(method, out, err)
		}
		return answer
	}
	first := ask("publish", "first", []byte(`{}`)).State.Publication
	if first == nil {
		t.Fatal("nothing published")
	}
	// reader is one Settings read of a receipt: each call is a check it makes
	// while its native IO runs.
	reader := func(receipt wire.ComputerAuthorityPublication) func() error {
		held, err := ingress.root.Lease(ctx, publication.LeaseQuery{Publication: connectordesktop.PublicationFromWire(receipt)})
		if err != nil {
			t.Fatal(err)
		}
		return func() error {
			return held.Lease.WithCurrent(ctx, func(*authority.Approval) error { return nil })
		}
	}
	read := reader(*first)
	fence, err := strconv.ParseUint(first.Fence, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	host := repo.ConnectorHost{ProfileID: "profile", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: 1}
	guard := publication.NewGuard(ingress.root, &sync.Mutex{}, ctx, host, connectordesktop.PublicationFromWire(*first), fence)
	connected := func() (current bool) {
		_ = guard.WithConnectorCurrent(ctx, host, func(ok bool) error { current = ok; return nil })
		return current
	}
	renewable := func() error { return ingress.withRenewalCurrent(ctx, nil, func() error { return nil }) }
	if err := read(); err != nil || !connected() || renewable() != nil {
		t.Fatal("served before the removal", err)
	}
	admit := func(turn string, receipt wire.ComputerAuthorityPublication) error {
		_, err := ingress.Admit(ctx, "admit-"+turn, readIntentAdmission{Publication: receipt, SessionId: "session-" + turn, TaskId: "task-" + turn, TurnId: turn, WorkspaceIds: []string{writtenFolder}})
		return err
	}

	// The admission has claimed and Chat is writing: the Store has no
	// participant yet.
	blocked, release := make(chan struct{}), make(chan struct{})
	chat.journal.hook = func() { close(blocked); <-release }
	admitted := make(chan error, 1)
	go func() { admitted <- admit("claimed", *first) }()
	<-blocked
	remove, err := settingssvc.Changes{Settings: writer}.Applied(capability.AuthorityChange{Kind: "remove", Now: "2026-10-04T09:00:00.000Z", Input: []byte(`{"workspaceId":"` + writtenFolder + `"}`)})
	if err != nil {
		t.Fatal(err)
	}
	removed := make(chan capability.Recorded, 1)
	go func() {
		answer, err := remove(ctx)
		if err != nil {
			t.Error("the removal", err)
		}
		removed <- answer
	}()

	// Well inside the wait's bound of two seconds.
	for deadline := time.Now().Add(time.Second); read() == nil; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			close(release)
			t.Fatal("the read is served while the removal waits")
		}
	}
	if connected() || renewable() == nil {
		t.Error("a connector or a renewal is current beside the removal")
	}
	select {
	case answer := <-removed:
		t.Error("removed across the admission", answer.Status)
		removed <- answer
	default:
	}
	close(release)
	if err := <-admitted; err != nil {
		t.Fatal("the claimed admission", err)
	}
	answer := <-removed
	if answer.Status != capability.RecordDone || ingress.rootState().Unknown() {
		t.Fatal("after the admission", answer.Status, answer.Code)
	}
	if read() == nil || connected() {
		t.Error("served after the removal")
	}
	shown := shownState(t, methods)
	next := shown.Publication
	if next == nil {
		t.Fatal("nothing published after the removal", shown.Served)
	}
	if err := reader(*next)(); err != nil || renewable() != nil {
		t.Fatal("the next publication does not serve", err)
	}
}

// A Quit still writes the settings after the root closed: the document spends its
// operation IDs in a set of its own.
func TestTheSettingsAreServedAfterTheRootClosed(t *testing.T) {
	ctx := context.Background()
	ingress, store, directory, _ := writtenRoot(t)
	runtime := &nativeRuntime{}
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

// shownText is the document of a state as the desktop reads it.
func shownText(t *testing.T, encoded *string) string {
	t.Helper()
	if encoded == nil {
		t.Fatal("no document is shown")
	}
	text, err := base64.StdEncoding.Strict().DecodeString(*encoded)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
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
		runtime := &nativeRuntime{}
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
		Body: []byte(`{"counter":"1","quit":false,"update":false,"agent":false,"configuring":false,"fresh":false}`)})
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
	change := func(rule func(settings.State) (settings.Delta, error)) settingssvc.Outcome {
		result, err := writer.Change(ctx, settingssvc.ChangeCommand{Rule: settings.Ruled(rule)})
		if err != nil {
			t.Fatal(err)
		}
		return result.Outcome
	}
	added := change(func(s settings.State) (settings.Delta, error) {
		return settings.Add(s, settings.AddCommand{WorkspaceID: id, Root: folder, Label: "Work", Home: "/nonexistent-home",
			Access: authority.ReadAccess, RootIdentity: &identity})
	})
	if added.Status != settingssvc.Done || added.Served.Kind != "granted" {
		t.Fatal("not published", added.Status, added.Code, added.Served.Kind)
	}
	if err := os.Chmod(launch.StateDirectory, 0o500); err != nil {
		t.Fatal(err)
	}
	refused := change(func(s settings.State) (settings.Delta, error) {
		return settings.SetAccess(s, id, authority.WriteAccess)
	})
	if err := os.Chmod(launch.StateDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	if refused.Status != settingssvc.Refused || refused.Served.Kind != "none" {
		t.Fatal("not withdrawn", refused.Status, refused.Code, refused.Served.Kind)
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
