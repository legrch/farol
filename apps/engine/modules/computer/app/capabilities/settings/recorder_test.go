package settings_test

// What a neighbour asks of the owner: each change it names, recorded in one turn.

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/tests/support/settingsfixture"
)

func startRecords(t *testing.T) (*settingscap.Capability, *memory) {
	t.Helper()
	file := &memory{}
	owner := owned(file)
	out := owner
	if out.Current(context.Background()) != nil {
		t.Fatal("nothing is shown before the owner read the file")
	}
	owner.Initialize(context.Background(), false)
	return out, file
}

func TestEveryRecordIsDecidedByItsRule(t *testing.T) {
	ctx, at := context.Background(), time.Unix(0, 0)
	out, file := startRecords(t)
	stopped := out.Record(ctx, request.Stopped(connector.Stop{Purpose: connector.StopRequested}, at))
	if stopped.Status != connector.RecordDone || stopped.Document.Count("revision") != file.saved.Count("revision") {
		t.Fatal(stopped.Status, stopped.Code)
	}
	// A document with no configured connector refuses every other record.
	for name, recorded := range map[string]connector.Recorded{
		"runtime": out.Record(ctx, request.Runtime(connector.RuntimeObservation{State: connector.RuntimeReady}, at)),
		"app":     out.Record(ctx, request.App(connector.AppSelection{})),
		"client":  out.Record(ctx, request.Client(connector.ClientSelection{}, at)),
	} {
		if recorded.Status != connector.RecordRefused || recorded.Code == "" {
			t.Fatal(name, recorded.Status, recorded.Code)
		}
	}
	if missing := out.Record(ctx, request.Credential(connector.CredentialMissing)); missing.Status != connector.RecordDone {
		t.Fatal(missing.Status, missing.Code)
	}
}

func TestAFailedWriteOfAStartIsNotDone(t *testing.T) {
	out, file := startRecords(t)
	file.refuses = true
	recorded := out.Record(context.Background(), request.Stopped(connector.Stop{Purpose: connector.StopRequested}, time.Unix(0, 0)))
	if recorded.Status == connector.RecordDone || recorded.Code != "SETTINGS_WRITE_FAILED" {
		t.Fatal(recorded.Status, recorded.Code)
	}
}

func credentialRecords(t *testing.T) (*settingscap.Capability, *memory) {
	t.Helper()
	file := &memory{}
	owner := owned(file)
	out := owner
	if out.Current(context.Background()) != nil {
		t.Fatal("nothing is shown before the owner read the file")
	}
	owner.Initialize(context.Background(), false)
	return out, file
}

func TestEveryChangeIsOneOfTheSettingsOwners(t *testing.T) {
	ctx := context.Background()
	out, file := credentialRecords(t)
	done := func(label string, recorded connector.Recorded) {
		t.Helper()
		if recorded.Status != connector.RecordDone || recorded.Document != nil && recorded.Document.Count("revision") != file.saved.Count("revision") {
			t.Fatal(label, recorded.Status, recorded.Code)
		}
	}
	done("tunnel", out.Record(ctx, request.Tunnel("tunnel_fixture")))
	done("credential", out.Record(ctx, request.Credential(connector.CredentialStored)))
	begun := out.Record(ctx, request.KeyBegun(nil))
	done("begin", begun)
	if !begun.Document.Flag("setup.connect.outcomeUnknown") {
		t.Fatal("no fence")
	}
	generation, revision := begun.Document.Count("connectors.secureMcp.generation"), begun.Document.Count("revision")
	done("release", out.Record(ctx, request.KeyReleased(generation, revision)))
	begun = out.Record(ctx, request.KeyBegun(nil))
	generation, revision = begun.Document.Count("connectors.secureMcp.generation"), begun.Document.Count("revision")
	done("complete", out.Record(ctx, request.KeyCompleted("tunnel_fixture", generation, revision)))
}

func TestASettlementOverAMovedFileSaysSo(t *testing.T) {
	ctx := context.Background()
	out, file := credentialRecords(t)
	begun := out.Record(ctx, request.KeyBegun(nil))
	file.moved = file.saved.With("revision", uint64(99))
	completed := out.Record(ctx, request.KeyCompleted("tunnel_fixture", begun.Document.Count("connectors.secureMcp.generation"), begun.Document.Count("revision")))
	if !completed.SourceChanged || completed.Status == connector.RecordDone {
		t.Fatal(completed.Status, completed.Code, completed.SourceChanged)
	}
}

func TestAFailedWriteOfTheKeyIsNotDone(t *testing.T) {
	out, file := credentialRecords(t)
	file.refuses = true
	recorded := out.Record(context.Background(), request.KeyBegun(nil))
	if recorded.Status == connector.RecordDone || recorded.Code != "SETTINGS_WRITE_FAILED" {
		t.Fatal(recorded.Status, recorded.Code)
	}
}

func TestAKeyFenceRequiresTheDisplayedComputerAtTheWriter(t *testing.T) {
	records, file := credentialRecords(t)
	before := file.saved
	got := records.Record(t.Context(), request.KeyBegun(&connector.KeyBinding{
		Revision:   before.Count("revision"),
		ComputerID: "another",
	}))
	if got.Status != connector.RecordRefused || file.saved != before {
		t.Fatal(got.Status, got.Code)
	}
}

const folderA = "00000000-0000-4000-8000-000000000001"

// folderRecords is the owner of one document of the recorded rows.
func folderRecords(t *testing.T, name string) (*settingscap.Capability, *memory) {
	t.Helper()
	raw, err := os.ReadFile("../../../../../../../tests/fixtures/folder-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Cases []struct {
			Name     string
			Document string
		}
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
	owner := settingscap.New(settingsfixture.Complete(settingscap.Deps{
		Documents: file,
		IDs:       freshIDs(func() string { return folderA }),
	}))
	out := owner
	if out.Current(context.Background()) != nil {
		t.Fatal("nothing is shown before the owner read the file")
	}
	owner.Initialize(context.Background(), false)
	return out, file
}

func TestEveryFolderChangeIsOneOfTheSettingsOwners(t *testing.T) {
	ctx := context.Background()
	out, file := folderRecords(t, "ready")
	done := func(label string, recorded connector.Recorded) {
		t.Helper()
		if recorded.Status != connector.RecordDone || recorded.Document == nil ||
			recorded.Document.Count("revision") != file.saved.Count("revision") {
			t.Fatal(label, recorded.Status, recorded.Code)
		}
	}
	identity := authority.RootIdentity{
		Device: "1",
		Inode:  "40",
	}
	done("add", out.Record(ctx, request.Added(settings.AddCommand{
		WorkspaceID:  "00000000-0000-4000-8000-0000000000aa",
		Root:         "/farol-folders/new",
		Label:        "new",
		Home:         "/farol-folders/home",
		Access:       authority.ReadAccess,
		RootIdentity: &identity,
	})))
	state, err := settings.Read(file.saved)
	if err != nil || len(state.Computer.Workspaces) != 4 {
		t.Fatal(err)
	}
	done("bind", out.Record(ctx, request.Bound(settings.BindCommand{
		WorkspaceID:      "00000000-0000-4000-8000-00000000000b",
		ExpectedRevision: state.Revision,
		ExpectedRoot:     "/farol-folders/b",
		RootIdentity: authority.RootIdentity{
			Device: "1",
			Inode:  "20",
		},
	})))
	state, err = settings.Read(file.saved)
	if err != nil {
		t.Fatal(err)
	}
	done("check", out.Record(ctx, request.Checked(settings.CheckCommand{
		WorkspaceID:        folderA,
		Expected:           state.Evidence(state.Folder(folderA)),
		ExpectedGeneration: file.saved.Count("computer.generation"),
		BuildID:            strings.Repeat("a", 64),
		RootIdentity: authority.RootIdentity{
			Device: "1",
			Inode:  "2",
		},
		Success: true,
		At:      "2026-10-04T09:00:00.000Z",
	})))
	revision := file.saved.Count("revision") + 1
	refused := out.Record(ctx, request.Verified(settings.VerifyCommand{WorkspaceID: folderA}, &revision))
	if refused.Status != connector.RecordRefused || refused.Code != "AUTHORITY_CHANGE_IN_PROGRESS" {
		t.Fatal(refused.Status, refused.Code)
	}
}

func TestAWithdrawalWritesNothingAfterQuit(t *testing.T) {
	ctx := context.Background()
	out, file := folderRecords(t, "ready")
	state, err := settings.Read(file.saved)
	if err != nil {
		t.Fatal(err)
	}
	w := state.Computer.Workspaces[0]
	gone := []settings.Observation{{
		WorkspaceID:  w.WorkspaceID,
		Root:         w.Root,
		RootIdentity: *w.RootIdentity,
		AccessCheck:  w.AccessCheck,
		Verified:     state.Step.Verified,
	}}
	writes := file.writes
	closed := out.Record(ctx, request.Withdrawn(gone, true))
	if closed.Status != connector.RecordRefused || closed.Code != "AUTHORITY_CHANGE_IN_PROGRESS" || file.writes != writes {
		t.Fatal(closed.Status, closed.Code)
	}
	if recorded := out.Record(ctx, request.Withdrawn(gone, false)); recorded.Status != connector.RecordDone || file.writes != writes+1 {
		t.Fatal(recorded.Status, recorded.Code)
	}
	// The evidence is gone already: nothing is written again.
	if recorded := out.Record(ctx, request.Withdrawn(gone, false)); recorded.Status == connector.RecordDone && file.writes != writes+1 {
		t.Fatal("an unchanged withdrawal was written")
	}
}

// The resume withdraws only the check it observed.
func TestTheResumesWithdrawalTakesTheChecksAway(t *testing.T) {
	ctx := context.Background()
	out, file := folderRecords(t, "ready")
	state, err := settings.Read(file.saved)
	if err != nil {
		t.Fatal(err)
	}
	w := state.Computer.Workspaces[0]
	if w.AccessCheck == nil {
		t.Fatal("the row holds no check")
	}
	command := settings.CheckCommand{
		WorkspaceID:        w.WorkspaceID,
		Expected:           state.Evidence(&w),
		ExpectedGeneration: state.Computer.Generation,
		BuildID:            strings.Repeat("a", 64),
		RootIdentity:       *w.RootIdentity,
	}
	recorded := out.Record(ctx, request.Checked(command))
	if recorded.Status != connector.RecordDone || recorded.Document.Count("revision") != state.Revision+1 {
		t.Fatal(recorded.Status, recorded.Code)
	}
	if after, err := settings.Read(recorded.Document); err != nil || after.Computer.Workspaces[0].AccessCheck != nil {
		t.Fatal("the check stayed", err)
	}
	command.ExpectedGeneration++
	if recorded = out.Record(ctx, request.Checked(command)); recorded.Status != connector.RecordRefused {
		t.Fatal(recorded.Status, recorded.Code)
	}
}

func TestAnUnknownEffectIsMarkedOnTheComputer(t *testing.T) {
	ctx := context.Background()
	out, file := folderRecords(t, "legacy")
	recorded := out.Record(ctx, request.Uncertain(folderA))
	if recorded.Status != connector.RecordDone || !file.saved.Flag("setup.computer.outcomeUnknown") ||
		file.saved.At("computer.pendingEdit") == nil {
		t.Fatal(recorded.Status, recorded.Code)
	}
}

func TestTheHistoricalEditIsCleared(t *testing.T) {
	ctx := context.Background()
	out, file := folderRecords(t, "legacy")
	const edit = "00000000-0000-4000-8000-0000000000ee"
	if recorded := out.Clear(ctx, edit); recorded.Status != connector.RecordDone || file.saved.At("computer.pendingEdit") != nil {
		t.Fatal(recorded.Status, recorded.Code)
	}
	if recorded := out.Clear(ctx, edit); recorded.Status != connector.RecordRefused {
		t.Fatal(recorded.Status)
	}
}

func TestTheDrainedRecordIsOneChangeOfTheSettingsOwner(t *testing.T) {
	ctx := context.Background()
	file := &memory{}
	owner := owned(file)
	out := owner
	drained := func() connector.Recorded {
		return owner.Record(ctx, request.Stopped(connector.Stop{Purpose: connector.StopForVerification}, time.Date(2026, 10, 4, 9, 0, 0, 0, time.UTC)))
	}
	if out.Current(ctx) != nil {
		t.Fatal("nothing is shown before the owner read the file")
	}
	if recorded := drained(); recorded.Status != connector.RecordRefused {
		t.Fatal(recorded.Status, recorded.Code)
	}
	owner.Initialize(ctx, false)
	save := func(result connector.Recorded) {
		t.Helper()
		if result.Status != connector.RecordDone || result.Code != "" {
			t.Fatal(result.Status, result.Code)
		}
	}
	save(owner.Record(ctx, request.Tunnel("tunnel_fixture")))
	save(owner.Record(ctx, request.Credential(connector.CredentialStored)))
	save(owner.Record(ctx, request.Client(connector.ClientSelection{
		ExecutablePath:   "/opt/tunnel-client",
		ExecutableSHA256: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		Version:          "1.0.0",
		Protocol:         "openai-tunnel-client/v1",
	}, time.Date(2026, 10, 4, 8, 0, 0, 0, time.UTC))))
	save(owner.Record(ctx, request.Runtime(connector.RuntimeObservation{State: connector.RuntimeReady,
		RuntimeGeneration:  "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd",
		ComputerGeneration: out.Current(ctx).Count("computer.generation"),
		BuildID:            "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"}, time.Date(2026, 10, 4, 8, 30, 0, 0, time.UTC))))

	file.refuses = true
	if recorded := drained(); recorded.Status != connector.RecordRefused || recorded.Code != "SETTINGS_WRITE_FAILED" {
		t.Fatal(recorded.Status, recorded.Code)
	}
	file.refuses = false
	recorded := drained()
	if recorded.Status != connector.RecordDone {
		t.Fatal(recorded.Status, recorded.Code)
	}
	held := out.Current(ctx)
	saved, err := settings.Restorable(held)
	if err != nil || held.Text("connectors.secureMcp.runtime.state") != "unreachable" ||
		held.Text("setup.connect.unavailable") != "CONNECTOR_UPDATE_DRAINED" || !connector.Resumable(saved) {
		t.Fatalf("%+v %v", saved.Settings, err)
	}
}

// A reread is the file as it now stands, or nothing where it cannot be read.
func TestARereadIsTheFileOrNothing(t *testing.T) {
	ctx := context.Background()
	file := &memory{}
	owner := owned(file)
	owner.Initialize(ctx, false)
	out := owner
	file.saved = file.saved.With("revision", float64(7))
	if out.Current(ctx).Count("revision") == 7 || out.Reread(ctx).Count("revision") != 7 || out.Current(ctx).Count("revision") != 7 {
		t.Fatal("the file was not read again")
	}
	file.broken = true
	if out.Reread(ctx) != nil || out.Current(ctx) == nil {
		t.Fatal("a file that cannot be read is no reread")
	}
}
