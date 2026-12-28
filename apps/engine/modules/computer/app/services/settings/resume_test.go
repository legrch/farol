package settings_test

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func TestTheDrainedRecordIsOneChangeOfTheSettingsOwner(t *testing.T) {
	ctx := context.Background()
	file := &memory{}
	owner := owned(file)
	out := app.Resumes{Settings: owner, Now: func() time.Time { return time.Date(2026, 10, 4, 9, 0, 0, 0, time.UTC) }}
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
	owner := owned(file)
	if _, err := owner.Initialize(ctx, app.InitializeCommand{}); err != nil {
		t.Fatal(err)
	}
	out := app.Resumes{Settings: owner}
	file.saved = file.saved.With("revision", float64(7))
	if out.Current(ctx).Count("revision") == 7 || out.Reread(ctx).Count("revision") != 7 || out.Current(ctx).Count("revision") != 7 {
		t.Fatal("the file was not read again")
	}
	file.broken = true
	if out.Reread(ctx) != nil || out.Current(ctx) == nil {
		t.Fatal("a file that cannot be read is no reread")
	}
}
