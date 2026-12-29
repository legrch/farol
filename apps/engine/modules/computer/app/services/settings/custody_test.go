package settings_test

import (
	"context"
	"testing"

	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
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

func TestAKeyFenceRequiresTheDisplayedComputerAtTheWriter(t *testing.T) {
	records, file := credentialRecords(t)
	before := file.saved
	got := records.BeginCredential(t.Context(), &connector.KeyBinding{Revision: before.Count("revision"), ComputerID: "another"})
	if got.Status != connector.RecordRefused || file.saved != before {
		t.Fatal(got.Status, got.Code)
	}
}
