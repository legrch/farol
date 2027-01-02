package task_test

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

	"github.com/legrch/farol/apps/engine/boot/container"
	publicationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	reservationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/reservation"
	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	computersettingspeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/settings"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	policycap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/policy"
	settingssvc "github.com/legrch/farol/apps/engine/modules/task/app/services/settings"
	tasksettingspeer "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/settings"
	policyclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/policy"
	settingsclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/settings"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/tests/support/mapping"
	"github.com/legrch/farol/tests/support/settingsfixture"
)

const (
	writtenComputer = "00000000-0000-4000-8000-000000000001"
	writtenFolder   = "00000000-0000-4000-8000-000000000002"
)

// unreadable is the real settings file with readings that a test makes fail.
type unreadable struct {
	*settingsrepo.Repo
	fail int
}

func (u *unreadable) LoadDocument() (*document.Object, error) {
	if u.fail > 0 {
		u.fail--
		return nil, errors.New("controlled read failure")
	}
	return u.Repo.LoadDocument()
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
func writtenRoot(t *testing.T) (*ComputerIngress, *accessrepo.Repo, func(string) string, *chatComputerFixture) {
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
	store, err := accessrepo.Create(directory("computer"), accessrepo.Binding{
		ProfileID:  "profile",
		OwnerID:    "owner-desktop",
		ComputerID: writtenComputer,
	}, accessrepo.Clock{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	chat := newChatComputerFixture(t)
	ingress := withClaims(&ComputerIngress{
		store:  store,
		native: &computerWorkspaceFixture{},
		peer: wire.Context{
			ProfileId:         "profile",
			BackendGeneration: "backend",
		},
		ownerID:           "owner-desktop",
		computerID:        writtenComputer,
		taskCurrentSource: container.TaskCurrentSource(),
	})
	ingress.attachChat(t, chat.service)
	return ingress, store, directory, chat
}

// unconnected is the owner of the authority over a connector that neither runs
// nor starts.
var unconnected = reservationcap.New(reservationcap.Deps{
	Starts:  idleConnector{},
	Records: noDocument{},
})

type idleConnector struct {
	capabilityport.AuthorityStarts
}

func (idleConnector) State() connector.Process { return connector.Process{} }

func taskReaders() computersettingspeer.Client {
	rules := policycap.New(policycap.Deps{
		Decoder:   policyclient.JSONDecoder{},
		Digester:  policyclient.SHA256Digester{},
		Supported: []string{"codex"},
	})
	current := tasksettingspeer.New(settingssvc.New(settingsclient.JSONDecoder{}, rules, settingsclient.JSONComparator{}))
	return computersettingspeer.New(current)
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
	files := &unreadable{Repo: opened}
	if _, err := files.SaveDocument(repoport.SaveDocumentParams{
		Document: checkedDocument(t),
		Fence:    repoport.DocumentFence{},
	}); err != nil {
		t.Fatal(err)
	}
	tasks := taskReaders()
	writer := settingscap.New(settingsfixture.Complete(settingscap.Deps{
		BuildID:     readBuildID,
		Documents:   files,
		History:     store,
		Tasks:       tasks,
		IDs:         fixtureIDs(func() string { return writtenComputer }),
		Delivery:    true,
		Deadlines:   systemclock.System{},
		Reservation: taskHolds{unconnected},
	}))
	if out := writer.Initialize(ctx, false); out.Status != settingscap.Done {
		t.Fatal(out, err)
	}
	served := container.SettingsDocuments(ingress.shared(), ingress.root, ingress.taskCurrentSource, unheard{})
	if !writer.Attach(served) {
		t.Fatal("not bound")
	}
	// Only the explicit publications below may retry the controlled reads.
	if err := writer.StopOwnWork(ctx); err != nil {
		t.Fatal(err)
	}
	methods := settingsMethods(t, writer, invocation.Claims())
	// answer is one publication asked over the wire, window what the window is
	// shown after it.
	operations := 0
	publish := func() (status string) {
		operations++
		out, err := methods["computer.settings.document.publish"].Handle(ctx, envelope.Request{
			OperationID: fmt.Sprintf("publish-%d", operations),
			Body:        json.RawMessage(`{}`),
		})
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
		_, err := ingress.Admit(ctx, "read-"+id, readIntentAdmission{
			Publication:  receipt,
			SessionId:    "session-" + id,
			TaskId:       "task-" + id,
			TurnId:       "turn-" + id,
			WorkspaceIds: []string{writtenFolder},
		})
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
	narrowing, err := request.Owned(authority.Change{
		Kind:  "exclude",
		Now:   "2026-10-04T09:00:00.000Z",
		Input: []byte(`{"workspaceId":"` + writtenFolder + `","excludedPaths":["/a/b"]}`),
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	narrowed := writer.Record(ctx, narrowing)
	saved, err := opened.LoadDocument()
	if err != nil || narrowed.Status != connector.RecordUnknown || !strings.Contains(string(document.Compact(saved)), `"/a/b"`) {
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
	if _, err := files.SaveDocument(repoport.SaveDocumentParams{
		Document: checkedDocument(t),
		Fence:    repoport.DocumentFence{},
	}); err != nil {
		t.Fatal(err)
	}
	tasks := taskReaders()
	writer := settingscap.New(settingsfixture.Complete(settingscap.Deps{
		BuildID:     readBuildID,
		Documents:   files,
		History:     store,
		Tasks:       tasks,
		IDs:         fixtureIDs(func() string { return writtenComputer }),
		Delivery:    true,
		Deadlines:   systemclock.System{},
		Reservation: taskHolds{unconnected},
	}))
	if out := writer.Initialize(ctx, false); out.Status != settingscap.Done {
		t.Fatal(out, err)
	}
	served := container.SettingsDocuments(ingress.shared(), ingress.root, ingress.taskCurrentSource, unheard{})
	if !writer.Attach(served) {
		t.Fatal("not bound")
	}
	methods := settingsMethods(t, writer, invocation.Claims())
	ask := func(method, operation string, body []byte) wire.SettingsDocumentAnswer {
		out, err := methods["computer.settings.document."+method].Handle(ctx, envelope.Request{
			OperationID: operation,
			Body:        body,
		})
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
		held, err := ingress.root.Lease(ctx, mapping.PublicationFromWire(receipt))
		if err != nil {
			t.Fatal(err)
		}
		return func() error {
			return held.WithCurrent(ctx, func(*authority.Approval) error { return nil })
		}
	}
	read := reader(*first)
	fence, err := strconv.ParseUint(first.Fence, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	host := connector.Host{
		Client:              identity.ChatGPT,
		ProfileID:           "profile",
		BackendGeneration:   "backend",
		RuntimeID:           "runtime",
		ConnectorGeneration: 1,
	}
	guard := publicationcap.NewGuard(ingress.root, &sync.Mutex{}, ctx, host, mapping.PublicationFromWire(*first), fence)
	connected := func() (current bool) {
		_ = guard.WithConnectorCurrent(ctx, capabilityport.WithConnectorCurrentParams{
			Host:    host,
			Inspect: func(ok bool) error { current = ok; return nil },
		})
		return current
	}
	renewable := func() error { return ingress.root.Refresh(ctx) }
	if err := read(); err != nil || !connected() || renewable() != nil {
		t.Fatal("served before the removal", err)
	}
	admit := func(turn string, receipt wire.ComputerAuthorityPublication) error {
		_, err := ingress.Admit(ctx, "admit-"+turn, readIntentAdmission{
			Publication:  receipt,
			SessionId:    "session-" + turn,
			TaskId:       "task-" + turn,
			TurnId:       turn,
			WorkspaceIds: []string{writtenFolder},
		})
		return err
	}

	// The admission has claimed and Chat is writing: the Store has no
	// participant yet.
	blocked, release := make(chan struct{}), make(chan struct{})
	chat.records.hook = func() { close(blocked); <-release }
	admitted := make(chan error, 1)
	go func() { admitted <- admit("claimed", *first) }()
	<-blocked
	removal, err := request.Owned(authority.Change{
		Kind:  "remove",
		Now:   "2026-10-04T09:00:00.000Z",
		Input: []byte(`{"workspaceId":"` + writtenFolder + `"}`),
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	removed := make(chan connector.Recorded, 1)
	go func() {
		removed <- writer.Record(ctx, removal)
	}()

	// Well inside the wait's bound of two seconds.
	for deadline := time.Now().Add(time.Second); read() == nil; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			close(release)
			t.Fatal("the read is served while the removal waits")
		}
	}
	if connected() {
		t.Error("a connector is current beside the removal")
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
	if answer.Status != connector.RecordDone || ingress.rootState().Unknown() {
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

// settingsMethods are the settings methods over owner as boot opens them.
func settingsMethods(t *testing.T, owner *settingscap.Capability, claim func(string) error) map[string]envelope.Method {
	t.Helper()
	methods, err := invocation.Open(container.SettingsCalls(owner, claim))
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

type fixtureIDs func() string

func (f fixtureIDs) NewID() string {
	return f()
}

type taskHolds struct {
	*reservationcap.Capability
}

func (h taskHolds) HoldPublication(ctx context.Context) *capabilityport.HoldPublicationResult {
	release, refusal := h.Capability.HoldPublication(ctx)
	return &capabilityport.HoldPublicationResult{
		Release: release,
		Refused: refusal,
	}
}

// noDocument holds no document for a refusal of the reservation to show.
type noDocument struct {
	capabilityport.AuthorityRecords
}

func (noDocument) Current(context.Context) *document.Object { return nil }

// unheard is a listener of publications that does nothing.
type unheard struct{}

func (unheard) Wake() {}
