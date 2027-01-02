package journal

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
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

func TestStopUnknownCannotAdvanceOrBeRefusedBeforeStop(t *testing.T) {
	r := stopTestRequest(1)
	l, _, _ := (StopLedger{Entries: []StopEntry{}}).Begin(r)
	e, _ := l.Find(r.OperationID)
	e.Phase = StopEffectIntent
	l = stopNext(t, l, e)
	refused := e
	refused.Phase = StopRefusedBeforeDispatch
	refused.Refusal = "cancelled_before_dispatch"
	if _, err := l.Update(r.OperationID, refused); !errors.Is(err, domain.ErrStopRefused) {
		t.Fatal("an admitted Stop cannot be declared undispatched", err)
	}
	e.Phase = StopUnresolved
	e.UnresolvedAt = StopEffectIntent
	e.Uncertainty = "stop_unconfirmed"
	l = stopNext(t, l, e)
	if !l.Pending() {
		t.Fatal("lost original Stop ACK released admission")
	}
	if e.Phase == StopComplete {
		t.Fatal(e.Phase)
	}
	if _, _, err := l.Begin(stopTestRequest(2)); !errors.Is(err, domain.ErrStopPending) {
		t.Fatal(err)
	}
	if _, err := l.Update(r.OperationID, e); !errors.Is(err, domain.ErrStopRefused) {
		t.Fatal("uncertain record redispatched", err)
	}
}
