//go:build darwin || linux

package container

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	settingssvc "github.com/legrch/farol/modules/computer/app/services/settings"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/domain/settings"
	folderrepo "github.com/legrch/farol/modules/computer/infra/repos/folder"
	"github.com/legrch/farol/transport/desktop"
)

// owedApproval is a native runtime with one published folder and a write that
// the disk refused after the approval was withdrawn for it.
func owedApproval(t *testing.T) (*nativeRuntime, *settingssvc.Service) {
	t.Helper()
	ctx := context.Background()
	launch, runtime := retirementStorageFixtureAs(t, true, false, "owner-desktop", false, func(l *NativeLaunch) { l.StateDirectory = launchState(t) })
	prepareNativeLaunch(t, runtime)
	// The authority is refused until the desktop said what only it knows.
	offered, err := runtime.Methods()
	if err != nil {
		t.Fatal(err)
	}
	pushed, err := offered["computer.desktop.facts"].Handle(ctx, desktop.Request{OperationID: "facts",
		Body: []byte(`{"counter":"1","quit":false,"update":false,"agent":false,"configuring":false,"fresh":false}`)})
	if err != nil || pushed.Status != "ok" {
		t.Fatal(pushed, err)
	}
	writer, ok := runtime.document.Owner.(*settingssvc.Service)
	if !ok {
		t.Fatal("another writer")
	}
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

// The window's asking, over the runtime's own method table and wiring, serves
// an approval again that a refused write had withdrawn.
func TestNativeNextServesAnApprovalAgainAfterARefusedWrite(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes past the folder's mode")
	}
	runtime, _ := owedApproval(t)
	methods, err := runtime.Methods()
	if err != nil {
		t.Fatal(err)
	}
	after := "0"
	for until := time.Now().Add(10 * time.Second); time.Now().Before(until); {
		body := `{"after":"` + after + `","deadlineMillis":"` + strconv.FormatInt(time.Now().Add(time.Second).UnixMilli(), 10) + `"}`
		outcome, err := methods["computer.settings.document.next"].Handle(context.Background(), desktop.Request{Body: []byte(body)})
		if err != nil {
			t.Fatal(err)
		}
		var state wire.SettingsDocumentState
		if err := json.Unmarshal(outcome.Data, &state); err != nil {
			t.Fatal(err)
		}
		if state.Served == "granted" {
			return
		}
		after = state.Sequence
	}
	t.Fatal("the approval did not come back")
}

// Retirement closes the publication before it quiets the document. An owed
// approval must not be tried in between: a publication that is refused there
// would lose the writer.
func TestNativeRetirementPublishesNoOwedApproval(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes past the folder's mode")
	}
	ctx := context.Background()
	runtime, writer := owedApproval(t)
	if err := runtime.closeOwnWork(); err != nil {
		t.Fatal(err)
	}
	if err := runtime.ingress.freezeForRetirement(ctx); err != nil {
		t.Fatal(err)
	}
	restored, err := writer.Restore(ctx, settingssvc.RestoreCommand{})
	if err != nil {
		t.Fatal(err)
	}
	shown, err := writer.Snapshot(ctx, settingssvc.SnapshotQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if restored.Served.Kind != "none" || shown.Document == nil {
		t.Fatal("the writer was lost or served", restored.Status, restored.Code, shown.Error)
	}
}
