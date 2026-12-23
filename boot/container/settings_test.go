package container

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/ports/repo"
	settingssvc "github.com/legrch/farol/modules/computer/app/services/settings"
	policydesktop "github.com/legrch/farol/modules/computer/desktop/policy"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/domain/document"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	settingsrepo "github.com/legrch/farol/modules/computer/infra/repos/settings"
	"github.com/legrch/farol/transport/desktop"
)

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
func writtenRoot(t *testing.T) (*ComputerIngress, *accessrepo.Store, func(string) string) {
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
	ingress, err := newComputerIngress(store, newChatComputerFixture(t).service, &computerWorkspaceFixture{}, wire.Context{ProfileId: "profile", BackendGeneration: "backend"}, "owner-desktop", writtenComputer)
	if err != nil {
		t.Fatal(err)
	}
	return ingress, store, directory
}

// The composed writer's withdrawal lets the admission under way finish: while
// the effects gate is held, a publication of the settings leaves the fence
// where it is.
func TestStartedDocumentWithdrawalWaitsForTheAdmission(t *testing.T) {
	ctx := context.Background()
	ingress, _, directory := writtenRoot(t)
	runtime := &nativeRuntime{}
	runtime.ingress = ingress
	area := &settingsArea{launch: NativeLaunch{ComputerID: writtenComputer, SettingsMutations: true}, stores: &storageArea{buildID: strings.Repeat("c", 64)}}
	if err := runtime.startDocument(ctx, area, directory("state")); err != nil {
		t.Fatal(err)
	}
	publish := func(operation string) {
		out, err := runtime.document.Methods()["computer.settings.document.publish"].Handle(ctx, desktop.Request{OperationID: operation, Body: json.RawMessage(`{}`)})
		if err != nil || out == nil || out.Status != "ok" || !strings.Contains(string(out.Data), `"status":"done"`) {
			t.Error("publication", out, err)
		}
	}
	publish("first-publication")
	fence := ingress.rootState().Revision()
	done := make(chan struct{})
	ingress.effects.Lock()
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
	ingress.effects.Unlock()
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
	ingress, store, directory := writtenRoot(t)
	opened, err := settingsrepo.Open(directory("state"))
	if err != nil {
		t.Fatal(err)
	}
	files := &unreadable{File: opened}
	if _, err := files.Save(checkedDocument(t), repo.DocumentFence{}); err != nil {
		t.Fatal(err)
	}
	tasks, models := taskReaders()
	writer := settingssvc.New(settingssvc.Dependencies{Documents: files, Tasks: tasks, Models: models, NewID: func() string { return writtenComputer }, Delivery: true, WithTimeout: context.WithTimeout})
	if out, err := writer.Initialize(ctx, settingssvc.InitializeCommand{}); err != nil || out.Status != settingssvc.Done {
		t.Fatal(out, err)
	}
	served := &policydesktop.Authority{Deactivate: ingress.publisher().DeactivateAfterAdmission, Publish: ingress.publisher().Approved, NewID: desktop.NewID, Now: time.Now}
	if out, err := writer.Attach(ctx, settingssvc.AttachCommand{Authority: served}); err != nil || out.Status != settingssvc.Done {
		t.Fatal(out, err)
	}
	methods := (&policydesktop.Document{Owner: writer, Claim: policydesktop.Lifetime()}).Methods()
	// answer is one publication asked over the wire, window what the window is
	// shown after it.
	operations := 0
	publish := func() (status string) {
		operations++
		out, err := methods["computer.settings.document.publish"].Handle(ctx, desktop.Request{OperationID: fmt.Sprintf("publish-%d", operations), Body: json.RawMessage(`{}`)})
		if err != nil || out.Status != "ok" {
			t.Fatal(out, err)
		}
		var answer wire.SettingsDocumentAnswer
		if err := json.Unmarshal(out.Data, &answer); err != nil {
			t.Fatal(err)
		}
		return answer.Status
	}
	window := func() wire.SettingsDocumentState {
		body := fmt.Sprintf(`{"after":"0","deadlineMillis":"%d"}`, time.Now().Add(time.Second).UnixMilli())
		out, err := methods["computer.settings.document.next"].Handle(ctx, desktop.Request{Body: json.RawMessage(body)})
		if err != nil || out.Status != "ok" {
			t.Fatal(out, err)
		}
		var state wire.SettingsDocumentState
		if err := json.Unmarshal(out.Data, &state); err != nil {
			t.Fatal(err)
		}
		return state
	}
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
		_, err := ingress.intentDesktop().Admit(ctx, "read-"+id, wire.ChatComputerAdmissionRequest{Publication: receipt, SessionId: "session-" + id, TaskId: "task-" + id, TurnId: "turn-" + id, WorkspaceIds: []string{writtenFolder}})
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
	// It is the window's own exclusion of a path, over the wire.
	change, err := json.Marshal(wire.SettingsDocumentChange{Kind: "exclude", Now: "2026-10-04T09:00:00.000Z",
		Input: `{"workspaceId":"` + writtenFolder + `","excludedPaths":["/a/b"]}`})
	if err != nil {
		t.Fatal(err)
	}
	out, err := methods["computer.settings.document.change"].Handle(ctx, desktop.Request{OperationID: "narrowing", Body: change})
	if err != nil || out.Status != "ok" {
		t.Fatal(out, err)
	}
	var narrowed wire.SettingsDocumentAnswer
	if err := json.Unmarshal(out.Data, &narrowed); err != nil {
		t.Fatal(err)
	}
	saved, err := opened.Load()
	if err != nil || narrowed.Status != "unknown" || !strings.Contains(string(document.Compact(saved)), `"/a/b"`) {
		t.Fatal("the narrowing did not reach the file unread", narrowed.Status, narrowed.Code, err)
	}
	// The window is shown the document from before it, served by nothing.
	if strings.Contains(string(narrowed.State.Document), `"/a/b"`) || narrowed.State.Served != "none" || narrowed.State.Publication != nil {
		t.Fatal("shown after the narrowing", narrowed.State.Served)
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
		!slices.Equal(excluded(), []string{"/a/b"}) || !strings.Contains(string(after.Document), `"/a/b"`) {
		t.Fatal("served after the reading", after.Served, excluded())
	}
	if err := read(*after.Publication); err != nil {
		t.Fatal("chat read over the narrowed approval", err)
	}
}
