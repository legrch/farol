package settings_test

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func credentialRecords(t *testing.T) (app.Credentials, *memory) {
	t.Helper()
	file := &memory{}
	owner := owned(file)
	out := app.Credentials{Settings: owner}
	if out.Current(context.Background()) != nil {
		t.Fatal("nothing is shown before the owner read the file")
	}
	if _, err := owner.Initialize(context.Background(), app.InitializeCommand{}); err != nil {
		t.Fatal(err)
	}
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
	done("tunnel", out.SaveTunnel(ctx, "tunnel_fixture"))
	done("credential", out.SaveCredential(ctx, connector.CredentialStored))
	begun := out.BeginCredential(ctx, nil)
	done("begin", begun)
	if !begun.Document.Flag("setup.connect.outcomeUnknown") {
		t.Fatal("no fence")
	}
	generation, revision := begun.Document.Count("connectors.secureMcp.generation"), begun.Document.Count("revision")
	done("release", out.ReleaseCredential(ctx, generation, revision))
	begun = out.BeginCredential(ctx, nil)
	generation, revision = begun.Document.Count("connectors.secureMcp.generation"), begun.Document.Count("revision")
	done("complete", out.CompleteCredential(ctx, "tunnel_fixture", generation, revision))
	for label, recorded := range map[string]connector.Recorded{
		"pending": out.MarkPending(ctx, connector.AppScope{}, nil),
		"clear":   out.ClearPending(ctx, connector.PendingExpectation{}),
		"attach":  out.Attach(ctx, connector.AttachmentProof{}, nil, time.Unix(0, 0), nil),
	} {
		if recorded.Status != connector.RecordRefused || recorded.Code != "SETTINGS_INPUT_INVALID" {
			t.Fatal(label, recorded.Status, recorded.Code)
		}
	}
}

func TestASettlementOverAMovedFileSaysSo(t *testing.T) {
	ctx := context.Background()
	out, file := credentialRecords(t)
	begun := out.BeginCredential(ctx, nil)
	file.moved = file.saved.With("revision", uint64(99))
	completed := out.CompleteCredential(ctx, "tunnel_fixture",
		begun.Document.Count("connectors.secureMcp.generation"), begun.Document.Count("revision"))
	if !completed.SourceChanged || completed.Status == connector.RecordDone {
		t.Fatal(completed.Status, completed.Code, completed.SourceChanged)
	}
}

func TestAFailedWriteOfTheKeyIsNotDone(t *testing.T) {
	out, file := credentialRecords(t)
	file.refuses = true
	recorded := out.BeginCredential(context.Background(), nil)
	if recorded.Status == connector.RecordDone || recorded.Code != "SETTINGS_WRITE_FAILED" {
		t.Fatal(recorded.Status, recorded.Code)
	}
}

// challenged is the recorded document whose runtime waits for one challenge,
// with a second configured folder.
func challenged(t *testing.T) *document.Object {
	t.Helper()
	raw, err := os.ReadFile("../../../../../../../tests/fixtures/connector-credential-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct{ Cases []struct{ Name, Text string } }
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(table.Cases, func(c struct{ Name, Text string }) bool { return c.Name == "document:challenge" })
	value, err := document.Decode([]byte(table.Cases[at].Text))
	if err != nil {
		t.Fatal(err)
	}
	object, _ := value.(*document.Object)
	folders := object.List("computer.workspaces")
	first, _ := folders[0].(*document.Object)
	second := first.With("workspaceId", "00000000-0000-4000-8000-000000000009").With("root", "/tmp/farol-other-fixture")
	return object.With("computer.workspaces", append(folders, second))
}

func TestAnAttachmentIsRecordedOnlyForTheSelectedFolder(t *testing.T) {
	ctx := context.Background()
	selected, unselected := "00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000009"
	proof := connector.AttachmentProof{RuntimeGeneration: strings.Repeat("b", 64), ComputerGeneration: 1,
		BuildID: strings.Repeat("a", 64), ChallengeSHA256: strings.Repeat("c", 64), ReceiptSHA256: strings.Repeat("d", 64)}
	for folder, want := range map[string]connector.RecordStatus{unselected: connector.RecordRefused, selected: connector.RecordDone} {
		file := &memory{saved: challenged(t)}
		owner := owned(file)
		if _, err := owner.Initialize(ctx, app.InitializeCommand{}); err != nil {
			t.Fatal(err)
		}
		proof.WorkspaceID = &folder
		before := file.saved
		recorded := app.Credentials{Settings: owner}.Attach(ctx, proof, nil, time.Unix(0, 0), nil)
		if recorded.Status != want {
			t.Fatal(folder, recorded.Status, recorded.Code)
		}
		if want == connector.RecordRefused && file.saved != before {
			t.Fatal("a proof of an unselected folder was written")
		}
	}
}

// What a check was asked over may move after its owner looked last: the writer
// asks for the whole of it in its own turn.
func TestAnAttachmentIsRecordedOnlyOverTheScopeOfItsCheck(t *testing.T) {
	ctx := context.Background()
	folder := "00000000-0000-4000-8000-000000000001"
	proof := connector.AttachmentProof{WorkspaceID: &folder, RuntimeGeneration: strings.Repeat("b", 64), ComputerGeneration: 1,
		BuildID: strings.Repeat("a", 64), ChallengeSHA256: strings.Repeat("c", 64), ReceiptSHA256: strings.Repeat("d", 64)}
	scope := connector.AppScope{TunnelID: "tunnel_ui_fixture", ConnectorGeneration: 1, ComputerGeneration: 1,
		RuntimeGeneration: proof.RuntimeGeneration, ChallengeSHA256: proof.ChallengeSHA256, BuildID: proof.BuildID,
		WorkspaceID: &folder, AppName: "Fixture app"}
	for name, want := range map[string]connector.RecordStatus{"Another app": connector.RecordRefused, "Fixture app": connector.RecordDone} {
		file := &memory{saved: challenged(t)}
		owner := owned(file)
		if _, err := owner.Initialize(ctx, app.InitializeCommand{}); err != nil {
			t.Fatal(err)
		}
		// Only the scope says that the app moved: the folder and the proof hold.
		moved, err := owner.Change(ctx, app.ChangeCommand{Edit: func(before *document.Object) (*document.Object, error) {
			return before.With("connectors.secureMcp.chatgptApp.name", name), nil
		}})
		if err != nil || moved.Status != app.Done {
			t.Fatal(moved, err)
		}
		before := file.saved
		recorded := app.Credentials{Settings: owner}.Attach(ctx, proof, &scope, time.Unix(0, 0), nil)
		if recorded.Status != want {
			t.Fatal(name, recorded.Status, recorded.Code)
		}
		if want == connector.RecordRefused && file.saved != before {
			t.Fatal("a proof was written over another scope")
		}
	}
}

// The check a proof answered can be ended while the proof is recorded: the
// writer asks up to the moment the document is replaced.
func TestAnAttachmentOfAnEndedCheckIsNotWritten(t *testing.T) {
	ctx := context.Background()
	folder := "00000000-0000-4000-8000-000000000001"
	proof := connector.AttachmentProof{WorkspaceID: &folder, RuntimeGeneration: strings.Repeat("b", 64), ComputerGeneration: 1,
		BuildID: strings.Repeat("a", 64), ChallengeSHA256: strings.Repeat("c", 64), ReceiptSHA256: strings.Repeat("d", 64)}
	record := func(ends int) (int, bool, connector.Recorded) {
		file := &memory{saved: challenged(t)}
		owner := owned(file)
		if _, err := owner.Initialize(ctx, app.InitializeCommand{}); err != nil {
			t.Fatal(err)
		}
		before, asked := file.saved, 0
		recorded := app.Credentials{Settings: owner}.Attach(ctx, proof, nil, time.Unix(0, 0), func() bool {
			asked++
			return asked != ends
		})
		return asked, file.saved != before, recorded
	}
	asked, written, recorded := record(0)
	if recorded.Status != connector.RecordDone || !written || asked < 3 {
		t.Fatal(asked, written, recorded)
	}
	for ends := 1; ends <= asked; ends++ {
		if _, written, recorded := record(ends); written || recorded.Status != connector.RecordRefused {
			t.Fatal("ended at the question", ends, written, recorded)
		}
	}
}

func TestAKeyFenceRequiresTheDisplayedComputerAtTheWriter(t *testing.T) {
	records, file := credentialRecords(t)
	before := file.saved
	got := records.BeginCredential(t.Context(), &connector.KeyBinding{Revision: before.Count("revision"), ComputerID: "another"})
	if got.Status != connector.RecordRefused || file.saved != before {
		t.Fatal(got.Status, got.Code)
	}
}
