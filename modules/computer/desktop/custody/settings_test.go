package custody

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/ports/repo"
	app "github.com/legrch/farol/modules/computer/app/services/settings"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/domain/document"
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

func (m *memory) Fence() {}

func records(t *testing.T) (Records, *memory) {
	t.Helper()
	file := &memory{}
	owner := app.New(app.Dependencies{Documents: file, NewID: func() string { return "00000000-0000-4000-8000-000000000001" }})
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
