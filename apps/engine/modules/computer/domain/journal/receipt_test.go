package journal

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func TestStopCertificateRequiresOriginalACKsAndCleanup(t *testing.T) {
	r := stopTestRequest(1)
	l := stopCompleteFixture(t, r)
	e, _ := l.Find(r.OperationID)
	c, err := e.Certificate()
	if err != nil || c.Request != r || c.Settings.Revision != "8" {
		t.Fatal(c, err)
	}
	for _, mutate := range []func(*StopEntry){
		func(e *StopEntry) { e.Closure.RuntimeID = "wrong-runtime" },
		func(e *StopEntry) { e.Closure.BackendGeneration = "wrong-backend" },
		func(e *StopEntry) { e.Closure.EffectID = e.Request.SettingsEffectID },
		func(e *StopEntry) { e.SettingsAck.DocumentDigest = e.Request.SettingsDigest },
		func(e *StopEntry) { e.SettingsAck.Revision = "7" },
		func(e *StopEntry) { e.SettingsAck.ConsentDigest = strings.Repeat("9", 64) },
		func(e *StopEntry) { e.SettingsIntent.NextRevision = "9" },
		func(e *StopEntry) { e.CleanupAck = nil },
		func(e *StopEntry) { e.CleanupAck.EffectID = e.Request.StopEffectID },
		func(e *StopEntry) { e.Phase = StopAcknowledged },
	} {
		bad := e.Clone()
		mutate(&bad)
		if bad.Valid() {
			t.Fatalf("fabricated certificate accepted: %+v", bad)
		}
	}
	copy := l.Clone()
	copy.Entries[0].Closure.RuntimeID = "mutated"
	if !l.Valid() {
		t.Fatal("caller mutated retained original")
	}
}

func TestStopSettingsPlanAndACKCannotBeReplaced(t *testing.T) {
	r := stopTestRequest(1)
	full := stopCompleteFixture(t, r)
	e, _ := full.Find(r.OperationID)
	e.Phase = StoppedSettingsIntent
	e.SettingsAck = nil
	e.CleanupAck = nil
	l := StopLedger{Entries: []StopEntry{e}}
	if !l.Valid() {
		t.Fatal("fixture invalid")
	}
	next := e.Clone()
	next.Phase = StoppedSettingsAcknowledged
	ack := full.Entries[0].SettingsAck
	copy := *ack
	next.SettingsAck = &copy
	next.SettingsIntent.NextDigest = strings.Repeat("3", 64)
	next.SettingsAck.DocumentDigest = next.SettingsIntent.NextDigest
	if _, err := l.Update(r.OperationID, next); !errors.Is(err, domain.ErrStopRefused) {
		t.Fatal("new equal bytes substituted original Settings intent", err)
	}
}

func TestStopCertificateGoldenBytes(t *testing.T) {
	const want = `{"request":{"operationId":"operation","requestDigest":"","commandKind":"quit","commandDigest":"","purpose":"quit","profileId":"","ownerId":"","computerId":"","workspaceId":"","root":"","consentDigest":"","expectedRevision":"","computerGeneration":"","connectorGeneration":"","settingsDigest":"","bootUuid":"","hostLifetimeId":"","backendGeneration":"","runtimeId":"","buildId":"","stopEffectId":"","settingsEffectId":"","cleanupEffectId":""},"closure":{"effectId":"stop","backendGeneration":"","runtimeId":"","lifecycleId":"","stopRevision":"","preparationRevision":"","closureOperationId":"","closureDigest":""},"settings":{"effectId":"set","revision":"","documentDigest":"","computerGeneration":"","connectorGeneration":"","consentDigest":""},"cleanup":{"effectId":"cleanup","backendGeneration":"","runtimeId":"","digest":""}}`
	value := StopCertificate{Request: StopRequest{OperationID: "operation", CommandKind: "quit", Purpose: "quit"}, Closure: StopClosure{EffectID: "stop"}, Settings: StopSettingsReceipt{EffectID: "set"}, Cleanup: StopCleanupReceipt{EffectID: "cleanup"}}
	got, err := json.Marshal(value)
	if err != nil || string(got) != want {
		t.Errorf("changed bytes: StopCertificate %s %v", got, err)
	}
	var read StopCertificate
	if err := json.Unmarshal([]byte(want), &read); err != nil || read != value {
		t.Error("certificate no longer reads", err)
	}
}
