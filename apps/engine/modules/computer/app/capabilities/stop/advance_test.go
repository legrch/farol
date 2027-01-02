package stop

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

func TestOriginalStopOwnerRequiresOriginalGoConnectorClosureReceipt(t *testing.T) {
	owner, store, connector := originalStopService()
	first, allowed, err := owner.Begin(context.Background(), originalStopSelection())
	if err != nil || !allowed {
		t.Fatal(err)
	}
	closure := &journal.StopClosure{
		EffectID:            first.Request.StopEffectID,
		BackendGeneration:   first.Request.BackendGeneration,
		RuntimeID:           first.Request.RuntimeID,
		LifecycleID:         "77777777-7777-4777-8777-777777777777",
		StopRevision:        "1",
		PreparationRevision: "0",
		ClosureOperationID:  "44444444-4444-4444-8444-444444444444",
		ClosureDigest:       strings.Repeat("f", 64),
	}
	connector.verified = false
	if _, err := owner.Advance(context.Background(), stopTestParent, journal.StopAcknowledged, closure, nil, nil, nil); err == nil {
		t.Fatal("unverified connector close became durable Stop ACK")
	}
	if store.advances != 1 {
		t.Fatal("refused closure touched original ledger")
	}
	connector.verified = true
	bad := *closure
	bad.RuntimeID = "foreign"
	if _, err := owner.Advance(context.Background(), stopTestParent, journal.StopAcknowledged, &bad, nil, nil, nil); err == nil {
		t.Fatal("crossed runtime became original Stop ACK")
	}
	verified, err := owner.Advance(context.Background(), stopTestParent, journal.StopAcknowledged, closure, nil, nil, nil)
	if err != nil || verified.Phase != journal.StopAcknowledged ||
		connector.verifyCalls != 3 {
		t.Fatal("original positive close not recorded", err)
	}
	if _, err := owner.Advance(context.Background(), stopTestParent, journal.StopAcknowledged, closure, nil, nil, nil); err == nil {
		t.Fatal("duplicate positive ACK replayed phase")
	}
}

func TestOriginalStopOwnerRefusesUnknownSettingsWithoutTerminalCertificate(t *testing.T) {
	owner, store, _ := originalStopService()
	first, allowed, err := owner.Begin(context.Background(), originalStopSelection())
	if err != nil || !allowed {
		t.Fatal(err)
	}
	closure := &journal.StopClosure{
		EffectID:            first.Request.StopEffectID,
		BackendGeneration:   first.Request.BackendGeneration,
		RuntimeID:           first.Request.RuntimeID,
		LifecycleID:         "77777777-7777-4777-8777-777777777777",
		StopRevision:        "1",
		PreparationRevision: "0",
		ClosureOperationID:  "44444444-4444-4444-8444-444444444444",
		ClosureDigest:       strings.Repeat("f", 64),
	}
	if _, err := owner.Advance(context.Background(), stopTestParent, journal.StopAcknowledged, closure, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	plan := &journal.StopSettingsPlan{
		EffectID:            first.Request.SettingsEffectID,
		ExpectedRevision:    first.Request.ExpectedRevision,
		ExpectedDigest:      first.Request.SettingsDigest,
		NextRevision:        "4",
		NextDigest:          strings.Repeat("1", 64),
		ComputerGeneration:  first.Request.ComputerGeneration,
		ConnectorGeneration: first.Request.ConnectorGeneration,
		ConsentDigest:       first.Request.ConsentDigest,
	}
	if _, err := owner.Advance(context.Background(), stopTestParent, journal.StoppedSettingsIntent, nil, plan, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Advance(context.Background(), stopTestParent, journal.StopComplete, nil, nil, nil, nil); err == nil {
		t.Fatal("missing Settings original ACK and cleanup became certificate")
	}
	if store.ledger.Entries[0].Phase != journal.StoppedSettingsIntent || !store.ledger.Pending() {
		t.Fatal("unknown Settings was silently settled")
	}
}

func TestOriginalCleanupAndTerminalRequireFreshGoConnectorClosureWitness(t *testing.T) {
	owner, store, connector := originalStopService()
	ctx := context.Background()
	entry, allowed, err := owner.Begin(ctx, originalStopSelection())
	if err != nil || !allowed {
		t.Fatal(err)
	}
	closure := &journal.StopClosure{
		EffectID:            entry.Request.StopEffectID,
		BackendGeneration:   entry.Request.BackendGeneration,
		RuntimeID:           entry.Request.RuntimeID,
		LifecycleID:         "77777777-7777-4777-8777-777777777777",
		StopRevision:        "1",
		PreparationRevision: "0",
		ClosureOperationID:  "44444444-4444-4444-8444-444444444444",
		ClosureDigest:       strings.Repeat("f", 64),
	}
	if _, err := owner.Advance(ctx, stopTestParent, journal.StopAcknowledged, closure, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	plan := &journal.StopSettingsPlan{
		EffectID:            entry.Request.SettingsEffectID,
		ExpectedRevision:    entry.Request.ExpectedRevision,
		ExpectedDigest:      entry.Request.SettingsDigest,
		NextRevision:        "4",
		NextDigest:          strings.Repeat("1", 64),
		ComputerGeneration:  entry.Request.ComputerGeneration,
		ConnectorGeneration: entry.Request.ConnectorGeneration,
		ConsentDigest:       entry.Request.ConsentDigest,
	}
	if _, err := owner.Advance(ctx, stopTestParent, journal.StoppedSettingsIntent, nil, plan, nil, nil); err != nil {
		t.Fatal(err)
	}
	ack := &journal.StopSettingsReceipt{
		EffectID:            plan.EffectID,
		Revision:            plan.NextRevision,
		DocumentDigest:      plan.NextDigest,
		ComputerGeneration:  plan.ComputerGeneration,
		ConnectorGeneration: plan.ConnectorGeneration,
		ConsentDigest:       plan.ConsentDigest,
	}
	if _, err := owner.Advance(ctx, stopTestParent, journal.StoppedSettingsAcknowledged, nil, nil, ack, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Advance(ctx, stopTestParent, journal.StopCleanupIntent, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	cleanup := &journal.StopCleanupReceipt{
		EffectID:          entry.Request.CleanupEffectID,
		BackendGeneration: entry.Request.BackendGeneration,
		RuntimeID:         entry.Request.RuntimeID,
		Digest:            strings.Repeat("9", 64),
	}
	connector.verified = false
	if _, err := owner.Advance(ctx, stopTestParent, journal.StopCleanupAcknowledged, nil, nil, nil, cleanup); err == nil {
		t.Fatal("TS cleanup claimed a Go-absent original closure")
	}
	if store.ledger.Entries[0].Phase != journal.StopCleanupIntent {
		t.Fatal("unverified cleanup changed protected phase")
	}
	connector.verified = true
	if _, err := owner.Advance(ctx, stopTestParent, journal.StopCleanupAcknowledged, nil, nil, nil, cleanup); err != nil {
		t.Fatal("matching original Go closure should allow original cleanup readback", err)
	}
	connector.verified = false
	if _, err := owner.Advance(ctx, stopTestParent, journal.StopComplete, nil, nil, nil, nil); err == nil {
		t.Fatal("terminal certificate did not independently requalify Go closure")
	}
	if store.ledger.Entries[0].Phase != journal.StopCleanupAcknowledged {
		t.Fatal("unconfirmed terminal altered historical custody")
	}
	connector.verified = true
	if terminal, err := owner.Advance(ctx, stopTestParent, journal.StopComplete, nil, nil, nil, nil); err != nil ||
		terminal.Phase != journal.StopComplete || connector.verifyCalls < 4 {
		t.Fatal("known cleanup and original Go closure failed terminal", err)
	}
}
