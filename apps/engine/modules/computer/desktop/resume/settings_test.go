package resume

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
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// memory is the settings file in memory.
type memory struct {
	saved           *document.Object
	refuses, broken bool
}

func (m *memory) Load() (*document.Object, error) {
	if m.broken {
		return nil, errors.New("input/output error")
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

func TestTheDrainedRecordIsOneChangeOfTheSettingsOwner(t *testing.T) {
	ctx := context.Background()
	file := &memory{}
	owner := app.New(app.Dependencies{Documents: file, History: file, NewID: func() string { return "00000000-0000-4000-8000-000000000001" }})
	out := Records{Settings: owner, Now: func() time.Time { return time.Date(2026, 10, 4, 9, 0, 0, 0, time.UTC) }}
	if out.Current(ctx) != nil {
		t.Fatal("nothing is shown before the owner read the file")
	}
	if recorded := out.RecordDrained(ctx); recorded.Status != capability.RecordRefused {
		t.Fatal(recorded.Status, recorded.Code)
	}
	if _, err := owner.Initialize(ctx, app.InitializeCommand{}); err != nil {
		t.Fatal(err)
	}
	change := func(rule func(connector.Settings) (connector.Delta, error)) {
		t.Helper()
		result, err := owner.Change(ctx, app.ChangeCommand{Rule: settings.Recorded(rule)})
		if err != nil || result.Status != app.Done {
			t.Fatal(result.Code, err)
		}
	}
	change(func(s connector.Settings) (connector.Delta, error) {
		return connector.SelectTunnel(s, "tunnel_fixture")
	})
	change(func(s connector.Settings) (connector.Delta, error) {
		return connector.RecordCredential(s, connector.CredentialStored)
	})
	change(func(s connector.Settings) (connector.Delta, error) {
		return connector.SelectClient(s, connector.ClientSelection{ExecutablePath: "/opt/tunnel-client",
			ExecutableSHA256: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Version: "1.0.0",
			Protocol: "openai-tunnel-client/v1"}, "2026-10-04T08:00:00.000Z")
	})
	change(func(s connector.Settings) (connector.Delta, error) {
		return connector.ObserveRuntime(s, connector.RuntimeObservation{State: connector.RuntimeReady,
			RuntimeGeneration: "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd", ComputerGeneration: s.Computer.Generation,
			BuildID: "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"}, "2026-10-04T08:30:00.000Z")
	})

	file.refuses = true
	if recorded := out.RecordDrained(ctx); recorded.Status != capability.RecordRefused || recorded.Code != "SETTINGS_WRITE_FAILED" {
		t.Fatal(recorded.Status, recorded.Code)
	}
	file.refuses = false
	recorded := out.RecordDrained(ctx)
	if recorded.Status != capability.RecordDone {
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
	owner := app.New(app.Dependencies{Documents: file, History: file, NewID: func() string { return "00000000-0000-4000-8000-000000000001" }})
	if _, err := owner.Initialize(ctx, app.InitializeCommand{}); err != nil {
		t.Fatal(err)
	}
	out := Records{Settings: owner}
	file.saved = file.saved.With("revision", float64(7))
	if out.Current(ctx).Count("revision") == 7 || out.Reread(ctx).Count("revision") != 7 || out.Current(ctx).Count("revision") != 7 {
		t.Fatal("the file was not read again")
	}
	file.broken = true
	if out.Reread(ctx) != nil || out.Current(ctx) == nil {
		t.Fatal("a file that cannot be read is no reread")
	}
}
