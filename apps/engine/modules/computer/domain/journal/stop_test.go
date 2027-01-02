package journal

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func stopTestRequest(n int) StopRequest {
	id := func(offset int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n*10+offset) }
	return StopRequest{
		OperationID:         id(1),
		RequestDigest:       strings.Repeat("a", 64),
		CommandKind:         "computer.update-access",
		CommandDigest:       strings.Repeat("b", 64),
		Purpose:             "workspace-change",
		ProfileID:           "profile",
		OwnerID:             "owner",
		ComputerID:          "computer",
		WorkspaceID:         "workspace",
		Root:                "/approved",
		ConsentDigest:       strings.Repeat("c", 64),
		ExpectedRevision:    "7",
		ComputerGeneration:  "3",
		ConnectorGeneration: "2",
		SettingsDigest:      strings.Repeat("d", 64),
		BootUUID:            "11111111-1111-4111-8111-111111111111",
		HostLifetimeID:      "host",
		BackendGeneration:   "backend",
		RuntimeID:           "runtime",
		BuildID:             strings.Repeat("e", 64),
		StopEffectID:        id(2),
		SettingsEffectID:    id(3),
		CleanupEffectID:     id(4),
	}
}
func stopNext(t *testing.T, l StopLedger, e StopEntry) StopLedger {
	t.Helper()
	next, err := l.Update(e.Request.OperationID, e)
	if err != nil {
		t.Fatal(e.Phase, err)
	}
	return next
}
func stopCompleteFixture(t *testing.T, r StopRequest) StopLedger {
	t.Helper()
	l, admitted, err := (StopLedger{Entries: []StopEntry{}}).Begin(r)
	if err != nil || !admitted {
		t.Fatal(err)
	}
	e, _ := l.Find(r.OperationID)
	e.Phase = StopEffectIntent
	l = stopNext(t, l, e)
	e.Phase = StopAcknowledged
	e.Closure = &StopClosure{
		EffectID:            r.StopEffectID,
		BackendGeneration:   r.BackendGeneration,
		RuntimeID:           r.RuntimeID,
		LifecycleID:         "22222222-2222-4222-8222-222222222222",
		StopRevision:        "1",
		PreparationRevision: "0",
		ClosureOperationID:  "33333333-3333-4333-8333-333333333333",
		ClosureDigest:       strings.Repeat("f", 64),
	}
	l = stopNext(t, l, e)
	e.Phase = StoppedSettingsIntent
	e.SettingsIntent = &StopSettingsPlan{
		EffectID:            r.SettingsEffectID,
		ExpectedRevision:    r.ExpectedRevision,
		ExpectedDigest:      r.SettingsDigest,
		NextRevision:        "8",
		NextDigest:          strings.Repeat("1", 64),
		ComputerGeneration:  r.ComputerGeneration,
		ConnectorGeneration: r.ConnectorGeneration,
		ConsentDigest:       r.ConsentDigest,
	}
	l = stopNext(t, l, e)
	e.Phase = StoppedSettingsAcknowledged
	e.SettingsAck = &StopSettingsReceipt{
		EffectID:            r.SettingsEffectID,
		Revision:            "8",
		DocumentDigest:      strings.Repeat("1", 64),
		ComputerGeneration:  r.ComputerGeneration,
		ConnectorGeneration: r.ConnectorGeneration,
		ConsentDigest:       r.ConsentDigest,
	}
	l = stopNext(t, l, e)
	e.Phase = StopCleanupIntent
	l = stopNext(t, l, e)
	e.Phase = StopCleanupAcknowledged
	e.CleanupAck = &StopCleanupReceipt{
		EffectID:          r.CleanupEffectID,
		BackendGeneration: r.BackendGeneration,
		RuntimeID:         r.RuntimeID,
		Digest:            strings.Repeat("2", 64),
	}
	l = stopNext(t, l, e)
	e.Phase = StopComplete
	return stopNext(t, l, e)
}

// The stop prerequisite ledger.
func TestStopRecordsGoldenBytes(t *testing.T) {
	request := StopRequest{
		OperationID:         "operation",
		RequestDigest:       "request",
		CommandKind:         "computer.rebind-workspace",
		CommandDigest:       "command",
		Purpose:             "workspace-change",
		ProfileID:           "profile",
		OwnerID:             "owner",
		ComputerID:          "computer",
		WorkspaceID:         "workspace",
		Root:                "/Users/a<b>&c\u2028ж",
		ConsentDigest:       "consent",
		ExpectedRevision:    "18446744073709551615",
		ComputerGeneration:  "2",
		ConnectorGeneration: "3",
		SettingsDigest:      "settings",
		BootUUID:            "boot",
		HostLifetimeID:      "host",
		BackendGeneration:   "backend",
		RuntimeID:           "runtime",
		BuildID:             "build",
		StopEffectID:        "stop",
		SettingsEffectID:    "set",
		CleanupEffectID:     "cleanup",
		ChildOperationID:    "child",
		ChildMode:           "enrolled-rebind",
		ChildIntentDigest:   "intent",
	}
	bare := request
	bare.WorkspaceID, bare.Root, bare.ChildOperationID, bare.ChildMode, bare.ChildIntentDigest = "", "", "", "", ""
	closure := StopClosure{
		EffectID:            "stop",
		BackendGeneration:   "backend",
		RuntimeID:           "runtime",
		LifecycleID:         "lifecycle",
		StopRevision:        "5",
		PreparationRevision: "0",
		ClosureOperationID:  "closure",
		ClosureDigest:       "closed",
	}
	plan := StopSettingsPlan{
		EffectID:            "set",
		ExpectedRevision:    "4",
		ExpectedDigest:      "settings",
		NextRevision:        "5",
		NextDigest:          "next",
		ComputerGeneration:  "2",
		ConnectorGeneration: "3",
		ConsentDigest:       "consent",
	}
	saved := StopSettingsReceipt{
		EffectID:            "set",
		Revision:            "5",
		DocumentDigest:      "next",
		ComputerGeneration:  "2",
		ConnectorGeneration: "3",
		ConsentDigest:       "consent",
	}
	cleaned := StopCleanupReceipt{
		EffectID:          "cleanup",
		BackendGeneration: "backend",
		RuntimeID:         "runtime",
		Digest:            "cleaned",
	}
	for _, tc := range []struct {
		name  string
		value StopLedger
		want  string
	}{
		{"StopNil", StopLedger{}, `{"entries":null}`},
		{"StopEmpty", StopLedger{Entries: []StopEntry{}}, `{"entries":[]}`},
		{"StopFull", StopLedger{Entries: []StopEntry{
			{Request: bare, Phase: StopRefusedBeforeDispatch, Refusal: "cancelled_before_dispatch"},
			{
				Request:        request,
				Phase:          StopUnresolved,
				Closure:        &closure,
				SettingsIntent: &plan,
				SettingsAck:    &saved,
				CleanupAck:     &cleaned,
				UnresolvedAt:   StopCleanupAcknowledged,
				Uncertainty:    "cleanup_unconfirmed",
			},
		}}, `{"entries":[{"request":{"operationId":"operation","requestDigest":"request","commandKind":"computer.rebind-workspace","commandDigest":"command","purpose":"workspace-change","profileId":"profile","ownerId":"owner","computerId":"computer","workspaceId":"","root":"","consentDigest":"consent","expectedRevision":"18446744073709551615","computerGeneration":"2","connectorGeneration":"3","settingsDigest":"settings","bootUuid":"boot","hostLifetimeId":"host","backendGeneration":"backend","runtimeId":"runtime","buildId":"build","stopEffectId":"stop","settingsEffectId":"set","cleanupEffectId":"cleanup"},"phase":"refused_before_stop","refusal":"cancelled_before_dispatch"},{"request":{"operationId":"operation","requestDigest":"request","commandKind":"computer.rebind-workspace","commandDigest":"command","purpose":"workspace-change","profileId":"profile","ownerId":"owner","computerId":"computer","workspaceId":"workspace","root":"/Users/a\u003cb\u003e\u0026c\u2028ж","consentDigest":"consent","expectedRevision":"18446744073709551615","computerGeneration":"2","connectorGeneration":"3","settingsDigest":"settings","bootUuid":"boot","hostLifetimeId":"host","backendGeneration":"backend","runtimeId":"runtime","buildId":"build","stopEffectId":"stop","settingsEffectId":"set","cleanupEffectId":"cleanup","childOperationId":"child","childMode":"enrolled-rebind","childIntentDigest":"intent"},"phase":"unresolved","closure":{"effectId":"stop","backendGeneration":"backend","runtimeId":"runtime","lifecycleId":"lifecycle","stopRevision":"5","preparationRevision":"0","closureOperationId":"closure","closureDigest":"closed"},"settingsIntent":{"effectId":"set","expectedRevision":"4","expectedDigest":"settings","nextRevision":"5","nextDigest":"next","computerGeneration":"2","connectorGeneration":"3","consentDigest":"consent"},"settingsAck":{"effectId":"set","revision":"5","documentDigest":"next","computerGeneration":"2","connectorGeneration":"3","consentDigest":"consent"},"cleanupAck":{"effectId":"cleanup","backendGeneration":"backend","runtimeId":"runtime","digest":"cleaned"},"unresolvedAt":"cleanup_ack","uncertainty":"cleanup_unconfirmed"}]}`},
	} {
		got, err := json.Marshal(tc.value)
		if err != nil || string(got) != tc.want {
			t.Errorf("changed bytes: %s %s %v", tc.name, got, err)
		}
		var read StopLedger
		if err := json.Unmarshal([]byte(tc.want), &read); err != nil || !reflect.DeepEqual(read, tc.value) {
			t.Error(tc.name, "no longer reads", err)
		}
	}
}
