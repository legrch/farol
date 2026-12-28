package settings_test

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func startRecords(t *testing.T) (app.Starts, *memory) {
	t.Helper()
	file := &memory{}
	owner := owned(file)
	out := app.Starts{Settings: owner}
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
	out, file := startRecords(t)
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

func TestAFailedWriteOfAStartIsNotDone(t *testing.T) {
	out, file := startRecords(t)
	file.refuses = true
	recorded := out.Stopped(context.Background(), connector.Stop{Purpose: connector.StopRequested}, time.Unix(0, 0))
	if recorded.Status == capability.RecordDone || recorded.Code != "SETTINGS_WRITE_FAILED" {
		t.Fatal(recorded.Status, recorded.Code)
	}
}
