package settings_test

import (
	"context"
	"testing"
	"time"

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
	if recorded := out.RecordDrained(ctx); recorded.Status != connector.RecordRefused {
		t.Fatal(recorded.Status, recorded.Code)
	}
	if _, err := owner.Initialize(ctx, app.InitializeCommand{}); err != nil {
		t.Fatal(err)
	}
	credentials := app.Credentials{Settings: owner}
	starts := app.Starts{Settings: owner}
	save := func(result connector.Recorded) {
		t.Helper()
		if result.Status != connector.RecordDone || result.Code != "" {
			t.Fatal(result.Status, result.Code)
		}
	}
	save(credentials.SaveTunnel(ctx, "tunnel_fixture"))
	save(credentials.SaveCredential(ctx, connector.CredentialStored))
	save(starts.Client(ctx, connector.ClientSelection{ExecutablePath: "/opt/tunnel-client",
		ExecutableSHA256: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Version: "1.0.0",
		Protocol: "openai-tunnel-client/v1"}, time.Date(2026, 10, 4, 8, 0, 0, 0, time.UTC)))
	save(starts.Runtime(ctx, connector.RuntimeObservation{State: connector.RuntimeReady,
		RuntimeGeneration:  "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd",
		ComputerGeneration: out.Current(ctx).Count("computer.generation"),
		BuildID:            "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"}, time.Date(2026, 10, 4, 8, 30, 0, 0, time.UTC)))

	file.refuses = true
	if recorded := out.RecordDrained(ctx); recorded.Status != connector.RecordRefused || recorded.Code != "SETTINGS_WRITE_FAILED" {
		t.Fatal(recorded.Status, recorded.Code)
	}
	file.refuses = false
	recorded := out.RecordDrained(ctx)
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
