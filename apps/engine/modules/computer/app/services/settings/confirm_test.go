package settings_test

import (
	"context"
	"strconv"
	"testing"
	"time"

	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
)

func TestACallOfChatGPTIsSavedOnce(t *testing.T) {
	ctx := context.Background()
	records, file := credentialRecords(t)
	records.SaveTunnel(ctx, "tunnel_fixture")
	generation := strconv.FormatUint(file.saved.Count("connectors.secureMcp.generation"), 10)
	free, holds, released := false, 0, 0
	confirmations := app.Confirmations{
		Settings: func() *app.Service { return records.Settings },
		Hold: func(context.Context) (func(), bool) {
			holds++
			return func() { released++ }, free
		},
		Now: func() time.Time { return time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC) },
	}
	unchanged := func(label string) {
		t.Helper()
		before := file.saved
		confirmations.Confirm(ctx, generation)
		if file.saved != before {
			t.Fatal(label, "wrote")
		}
	}
	// A change holds the authority: the next call records.
	unchanged("under a change")
	free = true
	file.refuses = true
	unchanged("a failed write")
	file.refuses = false
	if confirmations.Confirm(ctx, "999"); file.saved.At("connectors.secureMcp.confirmed") != nil {
		t.Fatal("a call of another generation was saved")
	}
	before := file.saved.Count("revision")
	confirmations.Confirm(ctx, generation)
	saved := file.saved.At("connectors.secureMcp.confirmed")
	if saved == nil || saved.Text("tunnelId") != "tunnel_fixture" || saved.Text("confirmedAt") != "2026-12-23T10:00:00.000Z" ||
		strconv.FormatUint(saved.Count("connectorGeneration"), 10) != generation || file.saved.Count("revision") != before+1 {
		t.Fatal("not saved")
	}
	asked := holds
	unchanged("a standing confirmation")
	// A standing confirmation asks for nothing on every later call.
	if holds != asked || released != 2 {
		t.Fatal("holds", holds, released)
	}
}

func TestConfirmationsWithoutAWriterRecordNothing(t *testing.T) {
	app.Confirmations{}.Confirm(context.Background(), "1")
	app.Confirmations{Settings: func() *app.Service { return nil }}.Confirm(context.Background(), "1")
}
