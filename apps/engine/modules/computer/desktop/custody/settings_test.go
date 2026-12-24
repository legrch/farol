package custody

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// memory is the settings file in memory. moved replaces what the next reads
// see, as another writer of the file would.
type memory struct {
	saved   *document.Object
	moved   *document.Object
	refuses bool
}

func (m *memory) Load() (*document.Object, error) {
	if m.moved != nil {
		return m.moved, nil
	}
	return m.saved, nil
}

func (m *memory) Save(next *document.Object, fence repo.DocumentFence) (bool, error) {
	if m.refuses {
		return false, errors.New("disk full")
	}
	for _, check := range []func() error{fence.BeforeWrite, fence.BeforePublication} {
		if check != nil {
			if err := check(); err != nil {
				return false, err
			}
		}
	}
	m.saved = next
	return true, nil
}

func (m *memory) SaveConditional(_, _ *document.Object, _ repo.DocumentFence) repo.DocumentWrite {
	return repo.DocumentWrite{Publication: repo.DocumentNotWritten}
}

func (m *memory) Fence()      {}
func (m *memory) Room() error { return nil }

// Approved says no approval was ever held: a first run.
func (m *memory) Approved(context.Context) (bool, error) { return false, nil }

func records(t *testing.T) (Records, *memory) {
	t.Helper()
	file := &memory{}
	owner := app.New(app.Dependencies{Documents: file, History: file, NewID: func() string { return "00000000-0000-4000-8000-000000000001" }})
	out := Records{Settings: owner}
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
	out, file := records(t)
	done := func(label string, recorded capability.Recorded) {
		t.Helper()
		if recorded.Status != capability.RecordDone || recorded.Document != nil && recorded.Document.Count("revision") != file.saved.Count("revision") {
			t.Fatal(label, recorded.Status, recorded.Code)
		}
	}
	done("tunnel", out.SaveTunnel(ctx, "tunnel_fixture"))
	done("credential", out.SaveCredential(ctx, connector.CredentialStored))
	begun := out.BeginCredential(ctx)
	done("begin", begun)
	if !begun.Document.Flag("setup.connect.outcomeUnknown") {
		t.Fatal("no fence")
	}
	generation, revision := begun.Document.Count("connectors.secureMcp.generation"), begun.Document.Count("revision")
	done("release", out.ReleaseCredential(ctx, generation, revision))
	begun = out.BeginCredential(ctx)
	generation, revision = begun.Document.Count("connectors.secureMcp.generation"), begun.Document.Count("revision")
	done("complete", out.CompleteCredential(ctx, "tunnel_fixture", generation, revision))
	for label, recorded := range map[string]capability.Recorded{
		"pending": out.MarkPending(ctx, connector.AppScope{}, nil),
		"clear":   out.ClearPending(ctx, connector.PendingExpectation{}),
		"attach":  out.Attach(ctx, connector.AttachmentProof{}, time.Unix(0, 0)),
	} {
		if recorded.Status != capability.RecordRefused || recorded.Code != "SETTINGS_INPUT_INVALID" {
			t.Fatal(label, recorded.Status, recorded.Code)
		}
	}
}

func TestASettlementOverAMovedFileSaysSo(t *testing.T) {
	ctx := context.Background()
	out, file := records(t)
	begun := out.BeginCredential(ctx)
	file.moved = file.saved.With("revision", uint64(99))
	completed := out.CompleteCredential(ctx, "tunnel_fixture",
		begun.Document.Count("connectors.secureMcp.generation"), begun.Document.Count("revision"))
	if !completed.SourceChanged || completed.Status == capability.RecordDone {
		t.Fatal(completed.Status, completed.Code, completed.SourceChanged)
	}
}

func TestAFailedWriteIsNotDone(t *testing.T) {
	out, file := records(t)
	file.refuses = true
	recorded := out.BeginCredential(context.Background())
	if recorded.Status == capability.RecordDone || recorded.Code != "SETTINGS_WRITE_FAILED" {
		t.Fatal(recorded.Status, recorded.Code)
	}
}

// challenged is the recorded document whose runtime waits for one challenge,
// with a second configured folder.
func challenged(t *testing.T) *document.Object {
	t.Helper()
	raw, err := os.ReadFile("../../../../../../tests/fixtures/connector-credential-cases.json")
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
	for folder, want := range map[string]capability.RecordStatus{unselected: capability.RecordRefused, selected: capability.RecordDone} {
		file := &memory{saved: challenged(t)}
		owner := app.New(app.Dependencies{Documents: file, History: file, NewID: func() string { return "00000000-0000-4000-8000-000000000001" }})
		if _, err := owner.Initialize(ctx, app.InitializeCommand{}); err != nil {
			t.Fatal(err)
		}
		proof.WorkspaceID = &folder
		before := file.saved
		recorded := Records{Settings: owner}.Attach(ctx, proof, time.Unix(0, 0))
		if recorded.Status != want {
			t.Fatal(folder, recorded.Status, recorded.Code)
		}
		if want == capability.RecordRefused && file.saved != before {
			t.Fatal("a proof of an unselected folder was written")
		}
	}
}
