package settings_test

import (
	"context"
	"strconv"
	"testing"
	"time"

	app "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
)

func TestACallOfChatGPTIsSavedOnce(t *testing.T) {
	ctx := context.Background()
	records, file := credentialRecords(t)
	records.Record(ctx, request.Tunnel("tunnel_fixture"))
	generation := strconv.FormatUint(file.saved.Count("connectors.secureMcp.generation"), 10)
	free, holds, released := false, 0, 0
	confirmations := app.Confirmations{
		Settings: func() *app.Capability { return records },
		Hold: func(context.Context) (func(), bool) {
			holds++
			return func() { released++ }, free
		},
		Now: func() time.Time { return time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC) },
	}
	unchanged := func(label string) {
		t.Helper()
		before := file.saved
		if confirm := confirmations.Prepare(ctx, generation); confirm != nil {
			confirm()
		}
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
	if confirmations.Prepare(ctx, "999") != nil || file.saved.At("connectors.secureMcp.confirmed") != nil {
		t.Fatal("a call of another generation was saved")
	}
	before := file.saved.Count("revision")
	if confirm := confirmations.Prepare(ctx, generation); confirm != nil {
		confirm()
	}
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
	app.Confirmations{}.Prepare(context.Background(), "1")
	app.Confirmations{Settings: func() *app.Capability { return nil }}.Prepare(context.Background(), "1")
}

func TestSelectionBetweenDisclosureAndWrite(t *testing.T) {
	ctx := context.Background()
	records, file := credentialRecords(t)
	records.Record(ctx, request.Tunnel("tunnel_fixture"))
	generation := file.saved.Count("connectors.secureMcp.generation")
	choose := func(name string) {
		t.Helper()
		result := records.Record(ctx, request.App(connector.AppSelection{TunnelID: "tunnel_fixture", ConnectorGeneration: generation, Name: name}))
		if result.Status != connector.RecordDone {
			t.Fatal(result.Status)
		}
	}
	choose("Farol")

	confirmations := app.Confirmations{
		Settings: func() *app.Capability { return records },
		Hold: func(context.Context) (func(), bool) {
			return func() {}, true
		},
		Now: time.Now,
	}
	call := func() func() { return confirmations.Prepare(ctx, strconv.FormatUint(generation, 10)) }
	confirm := call()
	choose("Other")
	confirm()
	if file.saved.At("connectors.secureMcp.confirmed") != nil {
		t.Fatal("the previous call confirmed Other")
	}
	confirm = call()
	choose("Farol")
	choose("Other")
	confirm()
	if file.saved.At("connectors.secureMcp.confirmed") == nil {
		t.Fatal("returning to the same name lost the call")
	}
}
