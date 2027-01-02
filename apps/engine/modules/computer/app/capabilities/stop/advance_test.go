package stop

import (
	"context"
	"strings"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

func TestOriginalStopOwnerRequiresOriginalGoConnectorClosureReceipt(t *testing.T) {
	owner, store, connector := originalStopService()
	first, err := owner.Begin(context.Background(), originalStopSelection())
	if err != nil || !first.First {
		t.Fatal(err)
	}
	closure := &journal.StopClosure{
		EffectID:            first.Entry.Request.StopEffectID,
		BackendGeneration:   first.Entry.Request.BackendGeneration,
		RuntimeID:           first.Entry.Request.RuntimeID,
		LifecycleID:         "77777777-7777-4777-8777-777777777777",
		StopRevision:        "1",
		PreparationRevision: "0",
		ClosureOperationID:  "44444444-4444-4444-8444-444444444444",
		ClosureDigest:       strings.Repeat("f", 64),
	}
	connector.verified = false
	if _, err := owner.Advance(context.Background(), capabilityport.AdvanceParams{
		ParentID: stopTestParent,
		Phase:    journal.StopAcknowledged,
		Closure:  closure,
	}); err == nil {
		t.Fatal("unverified connector close became durable Stop ACK")
	}
	if store.advances != 1 {
		t.Fatal("refused closure touched original ledger")
	}
	connector.verified = true
	bad := *closure
	bad.RuntimeID = "foreign"
	if _, err := owner.Advance(context.Background(), capabilityport.AdvanceParams{
		ParentID: stopTestParent,
		Phase:    journal.StopAcknowledged,
		Closure:  &bad,
	}); err == nil {
		t.Fatal("crossed runtime became original Stop ACK")
	}
	verified, err := owner.Advance(context.Background(), capabilityport.AdvanceParams{
		ParentID: stopTestParent,
		Phase:    journal.StopAcknowledged,
		Closure:  closure,
	})
	if err != nil || verified.Phase != journal.StopAcknowledged ||
		connector.verifyCalls != 3 {
		t.Fatal("original positive close not recorded", err)
	}
	if _, err := owner.Advance(context.Background(), capabilityport.AdvanceParams{
		ParentID: stopTestParent,
		Phase:    journal.StopAcknowledged,
		Closure:  closure,
	}); err == nil {
		t.Fatal("duplicate positive ACK replayed phase")
	}
}

func TestOriginalStopOwnerRefusesUnknownSettingsWithoutTerminalCertificate(t *testing.T) {
	owner, store, _ := originalStopService()
	first, err := owner.Begin(context.Background(), originalStopSelection())
	if err != nil || !first.First {
		t.Fatal(err)
	}
	closure := &journal.StopClosure{
		EffectID:            first.Entry.Request.StopEffectID,
		BackendGeneration:   first.Entry.Request.BackendGeneration,
		RuntimeID:           first.Entry.Request.RuntimeID,
		LifecycleID:         "77777777-7777-4777-8777-777777777777",
		StopRevision:        "1",
		PreparationRevision: "0",
		ClosureOperationID:  "44444444-4444-4444-8444-444444444444",
		ClosureDigest:       strings.Repeat("f", 64),
	}
	if _, err := owner.Advance(context.Background(), capabilityport.AdvanceParams{
		ParentID: stopTestParent,
		Phase:    journal.StopAcknowledged,
		Closure:  closure,
	}); err != nil {
		t.Fatal(err)
	}
	plan := &journal.StopSettingsPlan{
		EffectID:            first.Entry.Request.SettingsEffectID,
		ExpectedRevision:    first.Entry.Request.ExpectedRevision,
		ExpectedDigest:      first.Entry.Request.SettingsDigest,
		NextRevision:        "4",
		NextDigest:          strings.Repeat("1", 64),
		ComputerGeneration:  first.Entry.Request.ComputerGeneration,
		ConnectorGeneration: first.Entry.Request.ConnectorGeneration,
		ConsentDigest:       first.Entry.Request.ConsentDigest,
	}
	if _, err := owner.Advance(context.Background(), capabilityport.AdvanceParams{
		ParentID: stopTestParent,
		Phase:    journal.StoppedSettingsIntent,
		Plan:     plan,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Advance(context.Background(), capabilityport.AdvanceParams{
		ParentID: stopTestParent,
		Phase:    journal.StopComplete,
	}); err == nil {
		t.Fatal("missing Settings original ACK and cleanup became certificate")
	}
	if store.ledger.Entries[0].Phase != journal.StoppedSettingsIntent || !store.ledger.Pending() {
		t.Fatal("unknown Settings was silently settled")
	}
}

func TestOriginalCleanupAndTerminalRequireFreshGoConnectorClosureWitness(t *testing.T) {
	owner, store, connector := originalStopService()
	ctx := context.Background()
	begun, err := owner.Begin(ctx, originalStopSelection())
	if err != nil || !begun.First {
		t.Fatal(err)
	}
	closure := &journal.StopClosure{
		EffectID:            begun.Entry.Request.StopEffectID,
		BackendGeneration:   begun.Entry.Request.BackendGeneration,
		RuntimeID:           begun.Entry.Request.RuntimeID,
		LifecycleID:         "77777777-7777-4777-8777-777777777777",
		StopRevision:        "1",
		PreparationRevision: "0",
		ClosureOperationID:  "44444444-4444-4444-8444-444444444444",
		ClosureDigest:       strings.Repeat("f", 64),
	}
	if _, err := owner.Advance(ctx, capabilityport.AdvanceParams{
		ParentID: stopTestParent,
		Phase:    journal.StopAcknowledged,
		Closure:  closure,
	}); err != nil {
		t.Fatal(err)
	}
	plan := &journal.StopSettingsPlan{
		EffectID:            begun.Entry.Request.SettingsEffectID,
		ExpectedRevision:    begun.Entry.Request.ExpectedRevision,
		ExpectedDigest:      begun.Entry.Request.SettingsDigest,
		NextRevision:        "4",
		NextDigest:          strings.Repeat("1", 64),
		ComputerGeneration:  begun.Entry.Request.ComputerGeneration,
		ConnectorGeneration: begun.Entry.Request.ConnectorGeneration,
		ConsentDigest:       begun.Entry.Request.ConsentDigest,
	}
	if _, err := owner.Advance(ctx, capabilityport.AdvanceParams{
		ParentID: stopTestParent,
		Phase:    journal.StoppedSettingsIntent,
		Plan:     plan,
	}); err != nil {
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
	if _, err := owner.Advance(ctx, capabilityport.AdvanceParams{
		ParentID: stopTestParent,
		Phase:    journal.StoppedSettingsAcknowledged,
		Saved:    ack,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Advance(ctx, capabilityport.AdvanceParams{
		ParentID: stopTestParent,
		Phase:    journal.StopCleanupIntent,
	}); err != nil {
		t.Fatal(err)
	}
	cleanup := &journal.StopCleanupReceipt{
		EffectID:          begun.Entry.Request.CleanupEffectID,
		BackendGeneration: begun.Entry.Request.BackendGeneration,
		RuntimeID:         begun.Entry.Request.RuntimeID,
		Digest:            strings.Repeat("9", 64),
	}
	connector.verified = false
	if _, err := owner.Advance(ctx, capabilityport.AdvanceParams{
		ParentID: stopTestParent,
		Phase:    journal.StopCleanupAcknowledged,
		Cleanup:  cleanup,
	}); err == nil {
		t.Fatal("TS cleanup claimed a Go-absent original closure")
	}
	if store.ledger.Entries[0].Phase != journal.StopCleanupIntent {
		t.Fatal("unverified cleanup changed protected phase")
	}
	connector.verified = true
	if _, err := owner.Advance(ctx, capabilityport.AdvanceParams{
		ParentID: stopTestParent,
		Phase:    journal.StopCleanupAcknowledged,
		Cleanup:  cleanup,
	}); err != nil {
		t.Fatal("matching original Go closure should allow original cleanup readback", err)
	}
	connector.verified = false
	if _, err := owner.Advance(ctx, capabilityport.AdvanceParams{
		ParentID: stopTestParent,
		Phase:    journal.StopComplete,
	}); err == nil {
		t.Fatal("terminal certificate did not independently requalify Go closure")
	}
	if store.ledger.Entries[0].Phase != journal.StopCleanupAcknowledged {
		t.Fatal("unconfirmed terminal altered historical custody")
	}
	connector.verified = true
	if terminal, err := owner.Advance(ctx, capabilityport.AdvanceParams{
		ParentID: stopTestParent,
		Phase:    journal.StopComplete,
	}); err != nil ||
		terminal.Phase != journal.StopComplete || connector.verifyCalls < 4 {
		t.Fatal("known cleanup and original Go closure failed terminal", err)
	}
}
