package start

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// memory is the settings file in memory.
type memory struct {
	saved   *document.Object
	refuses bool
}

func (m *memory) Load() (*document.Object, error) { return m.saved, nil }

func (m *memory) Save(next *document.Object, _ repo.DocumentFence) (bool, error) {
	if m.refuses {
		return false, errors.New("disk full")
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

func TestEveryRecordIsDecidedByItsRule(t *testing.T) {
	ctx, at := context.Background(), time.Unix(0, 0)
	out, file := records(t)
	stopped := out.Stopped(ctx, connector.Stop{Purpose: connector.StopRequested}, at)
	if stopped.Status != capability.RecordDone || stopped.Document.Count("revision") != file.saved.Count("revision") {
		t.Fatal(stopped.Status, stopped.Code)
	}
	// A document with no configured connector refuses every other record.
	for name, recorded := range map[string]capability.Recorded{
		"runtime":   out.Runtime(ctx, connector.RuntimeObservation{State: connector.RuntimeReady}, at),
		"challenge": out.Challenge(ctx, connector.ChallengeRequest{}, at),
		"app":       out.App(ctx, connector.AppSelection{}),
		"client":    out.Client(ctx, connector.ClientSelection{}, at),
	} {
		if recorded.Status != capability.RecordRefused || recorded.Code == "" {
			t.Fatal(name, recorded.Status, recorded.Code)
		}
	}
	if missing := out.CredentialMissing(ctx); missing.Status != capability.RecordDone {
		t.Fatal(missing.Status, missing.Code)
	}
}

func TestAFailedWriteIsNotDone(t *testing.T) {
	out, file := records(t)
	file.refuses = true
	recorded := out.Stopped(context.Background(), connector.Stop{Purpose: connector.StopRequested}, time.Unix(0, 0))
	if recorded.Status == capability.RecordDone || recorded.Code != "SETTINGS_WRITE_FAILED" {
		t.Fatal(recorded.Status, recorded.Code)
	}
}
