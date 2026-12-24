package folder

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

const folderA = "00000000-0000-4000-8000-000000000001"

// memory is the settings file in memory.
type memory struct {
	saved  *document.Object
	writes int
}

func (m *memory) Load() (*document.Object, error) { return m.saved, nil }

func (m *memory) Save(next *document.Object, fence repo.DocumentFence) (bool, error) {
	for _, check := range []func() error{fence.BeforeWrite, fence.BeforePublication} {
		if check != nil {
			if err := check(); err != nil {
				return false, err
			}
		}
	}
	m.saved, m.writes = next, m.writes+1
	return true, nil
}

func (m *memory) SaveConditional(_, _ *document.Object, _ repo.DocumentFence) repo.DocumentWrite {
	return repo.DocumentWrite{Publication: repo.DocumentNotWritten}
}

func (m *memory) Fence()      {}
func (m *memory) Room() error { return nil }

// records is the adapter over the owner of one document of the recorded rows.
func records(t *testing.T, name string) (Records, *memory) {
	t.Helper()
	raw, err := os.ReadFile("../../../../../../tests/fixtures/folder-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Cases []struct{ Name, Document string }
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	file := &memory{}
	for _, one := range table.Cases {
		if one.Name == "document:"+name {
			value, err := document.Decode([]byte(one.Document))
			if err != nil {
				t.Fatal(err)
			}
			file.saved, _ = value.(*document.Object)
		}
	}
	owner := app.New(app.Dependencies{Documents: file, NewID: func() string { return folderA }})
	out := Records{Settings: owner}
	if out.Current(context.Background()) != nil {
		t.Fatal("nothing is shown before the owner read the file")
	}
	if _, err := owner.Initialize(context.Background(), app.InitializeCommand{}); err != nil {
		t.Fatal(err)
	}
	return out, file
}

func TestEveryFolderChangeIsOneOfTheSettingsOwners(t *testing.T) {
	ctx := context.Background()
	out, file := records(t, "ready")
	done := func(label string, recorded capability.Recorded) {
		t.Helper()
		if recorded.Status != capability.RecordDone || recorded.Document == nil ||
			recorded.Document.Count("revision") != file.saved.Count("revision") {
			t.Fatal(label, recorded.Status, recorded.Code)
		}
	}
	identity := authority.RootIdentity{Device: "1", Inode: "40"}
	done("add", out.Add(ctx, settings.AddCommand{WorkspaceID: "00000000-0000-4000-8000-0000000000aa", Root: "/farol-folders/new",
		Label: "new", Home: "/farol-folders/home", Access: authority.ReadAccess, RootIdentity: &identity}))
	state, err := settings.Read(file.saved)
	if err != nil || len(state.Computer.Workspaces) != 4 {
		t.Fatal(err)
	}
	done("bind", out.Bind(ctx, settings.BindCommand{WorkspaceID: "00000000-0000-4000-8000-00000000000b",
		ExpectedRevision: state.Revision, ExpectedRoot: "/farol-folders/b", RootIdentity: authority.RootIdentity{Device: "1", Inode: "20"}}))
	done("check", out.Check(ctx, settings.CheckCommand{WorkspaceID: folderA, ExpectedGeneration: file.saved.Count("computer.generation"),
		BuildID: strings.Repeat("a", 64), RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}, Success: true, At: "2026-10-04T09:00:00.000Z"}))
	revision := file.saved.Count("revision") + 1
	refused := out.Verify(ctx, capability.FolderVerification{Revision: &revision, Command: settings.VerifyCommand{WorkspaceID: folderA}})
	if refused.Status != capability.RecordRefused || refused.Code != "AUTHORITY_CHANGE_IN_PROGRESS" {
		t.Fatal(refused.Status, refused.Code)
	}
}

func TestAWithdrawalWritesNothingAfterQuit(t *testing.T) {
	ctx := context.Background()
	out, file := records(t, "ready")
	state, err := settings.Read(file.saved)
	if err != nil {
		t.Fatal(err)
	}
	w := state.Computer.Workspaces[0]
	gone := []settings.Observation{{WorkspaceID: w.WorkspaceID, Root: w.Root, RootIdentity: *w.RootIdentity,
		AccessCheck: w.AccessCheck, Verified: state.Step.Verified}}
	writes := file.writes
	closed := out.Withdraw(ctx, gone, true)
	if closed.Status != capability.RecordRefused || closed.Code != "AUTHORITY_CHANGE_IN_PROGRESS" || file.writes != writes {
		t.Fatal(closed.Status, closed.Code)
	}
	if recorded := out.Withdraw(ctx, gone, false); recorded.Status != capability.RecordDone || file.writes != writes+1 {
		t.Fatal(recorded.Status, recorded.Code)
	}
	// The evidence is gone already: nothing is written again.
	if recorded := out.Withdraw(ctx, gone, false); recorded.Status == capability.RecordDone && file.writes != writes+1 {
		t.Fatal("an unchanged withdrawal was written")
	}
}

// The resume withdraws a check as an unsuccessful one with nothing but the
// folder, its generation and the build.
func TestTheResumesWithdrawalTakesTheChecksAway(t *testing.T) {
	ctx := context.Background()
	out, file := records(t, "ready")
	state, err := settings.Read(file.saved)
	if err != nil {
		t.Fatal(err)
	}
	w := state.Computer.Workspaces[0]
	if w.AccessCheck == nil {
		t.Fatal("the row holds no check")
	}
	command := settings.CheckCommand{WorkspaceID: w.WorkspaceID, ExpectedGeneration: state.Computer.Generation,
		BuildID: strings.Repeat("a", 64), RootIdentity: *w.RootIdentity}
	recorded := out.Check(ctx, command)
	if recorded.Status != capability.RecordDone || recorded.Document.Count("revision") != state.Revision+1 {
		t.Fatal(recorded.Status, recorded.Code)
	}
	if after, err := settings.Read(recorded.Document); err != nil || after.Computer.Workspaces[0].AccessCheck != nil {
		t.Fatal("the check stayed", err)
	}
	command.ExpectedGeneration++
	if recorded = out.Check(ctx, command); recorded.Status != capability.RecordRefused {
		t.Fatal(recorded.Status, recorded.Code)
	}
}

func TestAnUnknownEffectIsMarkedOnTheComputer(t *testing.T) {
	ctx := context.Background()
	out, file := records(t, "legacy")
	recorded := out.MarkUnknown(ctx, folderA)
	if recorded.Status != capability.RecordDone || !file.saved.Flag("setup.computer.outcomeUnknown") ||
		file.saved.At("computer.pendingEdit") == nil {
		t.Fatal(recorded.Status, recorded.Code)
	}
}

func TestTheHistoricalEditIsCleared(t *testing.T) {
	ctx := context.Background()
	out, file := records(t, "legacy")
	const edit = "00000000-0000-4000-8000-0000000000ee"
	if recorded := out.ClearEdit(ctx, edit); recorded.Status != capability.RecordDone || file.saved.At("computer.pendingEdit") != nil {
		t.Fatal(recorded.Status, recorded.Code)
	}
	if recorded := out.ClearEdit(ctx, edit); recorded.Status != capability.RecordRefused {
		t.Fatal(recorded.Status)
	}
	out.ReleaseEdit(ctx, edit)
}
