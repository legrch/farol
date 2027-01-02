package settings_test

import (
	"context"
	"strconv"
	"testing"
	"time"

	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
)

func TestACallOfChatGPTIsSavedOnce(t *testing.T) {
	ctx := context.Background()
	free, holds, released := false, 0, 0
	records, file := confirming(t, func(context.Context) func() {
		holds++
		if !free {
			return nil
		}
		return func() { released++ }
	}, func() time.Time { return time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC) })
	generation := strconv.FormatUint(file.saved.Count("connectors.secureMcp.generation"), 10)
	unchanged := func(label string) {
		t.Helper()
		before := file.saved
		if confirm := records.Prepare(ctx, generation); confirm != nil {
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
	if records.Prepare(ctx, "999") != nil || file.saved.At("connectors.secureMcp.confirmed") != nil {
		t.Fatal("a call of another generation was saved")
	}
	before := file.saved.Count("revision")
	if confirm := records.Prepare(ctx, generation); confirm != nil {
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
	(*settingscap.Capability)(nil).Prepare(context.Background(), "1")
	records, file := confirming(t, nil, time.Now)
	generation := strconv.FormatUint(file.saved.Count("connectors.secureMcp.generation"), 10)
	if records.Prepare(context.Background(), generation) != nil {
		t.Fatal("a call was recorded with nothing to take the authority with")
	}
}

func TestSelectionBetweenDisclosureAndWrite(t *testing.T) {
	ctx := context.Background()
	records, file := confirming(t, func(context.Context) func() { return func() {} }, time.Now)
	generation := file.saved.Count("connectors.secureMcp.generation")
	choose := func(name string) {
		t.Helper()
		result := records.Record(ctx, request.App(connector.AppSelection{
			TunnelID:            "tunnel_fixture",
			ConnectorGeneration: generation,
			Name:                name,
		}))
		if result.Status != connector.RecordDone {
			t.Fatal(result.Status)
		}
	}
	choose("Farol")

	call := func() func() { return records.Prepare(ctx, strconv.FormatUint(generation, 10)) }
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

// confirming is an owner over a saved tunnel that may record a call of ChatGPT.
func confirming(t *testing.T, hold func(context.Context) func(), now func() time.Time) (*settingscap.Capability, *memory) {
	t.Helper()
	file := &memory{}
	var reservation capabilityport.SettingsReservation
	if hold != nil {
		reservation = confirmation{hold: hold}
	}
	owner := settingscap.New(settingscap.Deps{
		Documents:   file,
		History:     file,
		IDs:         freshIDs(func() string { return "00000000-0000-4000-8000-000000000001" }),
		Reservation: reservation,
		Now:         now,
	})
	owner.Initialize(t.Context(), false)
	owner.Record(t.Context(), request.Tunnel("tunnel_fixture"))
	return owner, file
}

type confirmation struct {
	capabilityport.SettingsReservation
	hold func(context.Context) func()
}

func (c confirmation) HoldChange(ctx context.Context) func() {
	return c.hold(ctx)
}

type freshIDs func() string

func (f freshIDs) NewID() string {
	return f()
}
