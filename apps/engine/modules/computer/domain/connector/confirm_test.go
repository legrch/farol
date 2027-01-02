package connector

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func TestConfirmSavesTheCallOfThisTunnelAndKeyOnce(t *testing.T) {
	before := observed(t, fresh(), RuntimeReady)
	after := wrote(t, before)(Confirm(before, recordNow))
	want := Confirmation{
		TunnelID:            "tunnel-1",
		ConnectorGeneration: before.Connector.Generation,
		ConfirmedAt:         recordNow,
	}
	if !after.Connector.Confirmed() || *after.Connector.Confirmation != want || after.Revision != before.Revision+1 ||
		after.Connect.NeedsAction != nil {
		t.Fatalf("%+v %+v", after.Connector.Confirmation, after.Connect)
	}
	again, err := Confirm(after, "2026-12-24T10:00:00.000Z")
	if err != nil || !again.Unchanged() {
		t.Fatal("a standing confirmation was written again", again, err)
	}
	if _, err := Confirm(Settings{}, recordNow); !errors.Is(err, domain.ErrConnectorInput) {
		t.Fatal("confirmed without a tunnel", err)
	}
}

func TestAConfirmationSettlesNoUnknownOutcome(t *testing.T) {
	for name, before := range map[string]Settings{
		"an unknown process": observed(t, fresh(), RuntimeUnknown),
		"a flag": func() Settings {
			s := observed(t, fresh(), RuntimeReady)
			s.Connect.OutcomeUnknown = true
			return s
		}(),
	} {
		after := wrote(t, before)(Confirm(before, recordNow))
		if after.Connect.OutcomeUnknown != before.Connect.OutcomeUnknown || !after.Uncertain() ||
			!same(after.Connector.Runtime, before.Connector.Runtime) {
			t.Errorf("%s: %+v", name, after.Connect)
		}
	}
}

func TestAConfirmationEndsWithItsTunnelItsKeyOrItsApp(t *testing.T) {
	confirmed := func(t *testing.T) Settings {
		before := fresh()
		return wrote(t, before)(Confirm(before, recordNow))
	}
	for name, change := range map[string]func(Settings) (Delta, error){
		"another tunnel": func(s Settings) (Delta, error) { return SelectTunnel(s, "tunnel-2") },
		"a removed key":  func(s Settings) (Delta, error) { return RecordCredential(s, CredentialMissing) },
		"a key change":   BeginCredential,
	} {
		before := confirmed(t)
		if after := wrote(t, before)(change(before)); after.Connector.Confirmed() {
			t.Errorf("%s keeps the confirmation", name)
		}
	}
	before := confirmed(t)
	chosen := wrote(t, before)(SelectApp(before, AppSelection{
		Name:                "Farol",
		TunnelID:            "tunnel-1",
		ConnectorGeneration: before.Connector.Generation,
	}))
	if !chosen.Connector.Confirmed() {
		t.Error("the first choice of an app ends the confirmation")
	}
	other := wrote(t, chosen)(SelectApp(chosen, AppSelection{
		Name:                "Other",
		TunnelID:            "tunnel-1",
		ConnectorGeneration: chosen.Connector.Generation,
	}))
	if other.Connector.Confirmed() {
		t.Error("another app keeps the confirmation")
	}
}

// A change of the folders or of the tunnel client moves the connector
// generation and keeps the tunnel and the key.
func TestAConfirmationFollowsAGenerationThatKeepsTheKey(t *testing.T) {
	ready := observed(t, fresh(), RuntimeReady)
	confirmed := wrote(t, ready)(Confirm(ready, recordNow))
	client := wrote(t, confirmed)(SelectClient(confirmed, ClientSelection{Version: "2"}, recordNow))
	moved := confirmed
	moved.Computer.Generation++
	folders := wrote(t, moved)(Invalidate(moved), nil)
	for name, after := range map[string]Settings{
		"the tunnel client": client,
		"the folders":       folders,
	} {
		if after.Connector.Generation == confirmed.Connector.Generation || !after.Connector.Confirmed() ||
			after.Connector.Confirmation.ConfirmedAt != recordNow {
			t.Errorf("%s: %+v", name, after.Connector)
		}
	}
}

func TestMismatchedConfirmationCannotFollowAGenerationBump(t *testing.T) {
	for _, proof := range []Confirmation{{"tunnel-1", 1, recordNow}, {"tunnel-1", 3, recordNow}, {"tunnel-2", 2, recordNow}} {
		before := observed(t, fresh(), RuntimeReady)
		before.Connector.Confirmation = &proof
		before.Computer.Generation++
		after := wrote(t, before)(Invalidate(before), nil)
		if after.Connector.Generation != 3 || after.Connector.Confirmation != nil {
			t.Errorf("carried %+v into generation %d", proof, after.Connector.Generation)
		}
	}
}

func TestConfirmationSurvivesStopAndRestartWithoutKeepingTheRuntime(t *testing.T) {
	ready := observed(t, fresh(), RuntimeReady)
	confirmed := wrote(t, ready)(Confirm(ready, recordNow))
	stopped := wrote(t, confirmed)(PublishStop(confirmed, Stop{Purpose: StopRequested}, recordNow))
	if !stopped.Connector.Confirmed() || stopped.Running("build") || Resumable(Restorable{Settings: stopped}) {
		t.Fatal("past contact was lost or treated as a running connector")
	}
	restarted := wrote(t, stopped)(ObserveRuntime(stopped, RuntimeObservation{
		State:              RuntimeReady,
		RuntimeGeneration:  "next",
		ComputerGeneration: stopped.Computer.Generation,
		BuildID:            "next-build",
	}, "2026-12-24T10:00:00.000Z"))
	if !restarted.Running("next-build") || !restarted.Connector.Confirmed() || restarted.Connector.Confirmation.ConfirmedAt != recordNow {
		t.Fatal("restart lost the first contact or failed to publish the next runtime")
	}
}
