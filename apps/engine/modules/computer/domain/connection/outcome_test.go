package connection

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestARefusedAnswerCarriesItsCode(t *testing.T) {
	want := Outcome{
		Status: connector.RecordRefused,
		Code:   "CONNECTOR_START_FAILED",
	}
	if got := Refused(domain.ErrConnectorStart); got != want {
		t.Fatal(got)
	}
}

func TestConnectAgreesWithDesktopSetupCodes(t *testing.T) {
	raw, err := os.ReadFile("../../../../../../tests/fixtures/connect.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases map[string]string
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for code, want := range cases {
		status := connector.RecordRefused
		if want == "unknown" {
			status = connector.RecordUnknown
		}
		result := Connected{
			Step: StepSavedConnection,
			Outcome: Outcome{
				Status: connector.RecordRefused,
				Code:   code,
			},
		}
		// A write with a confirmed refusal has its own code on the wire.
		if code == "SETTINGS_WRITE_FAILED" {
			result.Status = connector.RecordUnknown
		}
		result.Finish()
		if result.Status != status || result.Code != code || result.Effects().Connection != want {
			t.Errorf("%s: got %v %s %+v, want %s", code, result.Status, result.Code, result.Effects(), want)
		}
	}
}

// Every answered row of the former window receipt. A lost reply has no engine result.
func TestConnectEffects(t *testing.T) {
	for _, row := range []struct {
		step        Step
		status      connector.RecordStatus
		credentials string
		connection  string
	}{
		{StepDiscovery, connector.RecordRefused, "not-started", "not-started"},
		{StepStopping, connector.RecordRefused, "not-started", "not-started"},
		{StepKeyAdmission, connector.RecordRefused, "not-started", "not-started"},
		{StepKeySaved, connector.RecordRefused, "refused", "not-started"},
		{StepConnectAdmission, connector.RecordRefused, "saved", "not-started"},
		{StepConnecting, connector.RecordRefused, "saved", "refused"},
		{StepSavedConnection, connector.RecordRefused, "not-started", "refused"},
		{StepRepair, connector.RecordRefused, "not-started", "refused"},
		{StepSavedHealth, connector.RecordRefused, "not-started", "connected"},
		{StepHealth, connector.RecordRefused, "saved", "connected"},
		{StepDiscovery, connector.RecordUnknown, "not-started", "not-started"},
		{StepStopping, connector.RecordUnknown, "not-started", "not-started"},
		{StepKeyAdmission, connector.RecordUnknown, "not-started", "not-started"},
		{StepKeySaved, connector.RecordUnknown, "unknown", "not-started"},
		{StepConnectAdmission, connector.RecordUnknown, "saved", "not-started"},
		{StepConnecting, connector.RecordUnknown, "saved", "unknown"},
		{StepSavedConnection, connector.RecordUnknown, "not-started", "unknown"},
		{StepRepair, connector.RecordUnknown, "not-started", "unknown"},
		{StepSavedHealth, connector.RecordUnknown, "not-started", "connected"},
		{StepHealth, connector.RecordUnknown, "saved", "connected"},
		{StepConnected, connector.RecordDone, "saved", "connected"},
		{StepSavedComplete, connector.RecordDone, "not-started", "connected"},
	} {
		result := Connected{
			Step:    row.step,
			Outcome: Outcome{Status: row.status},
		}
		effects := result.Effects()
		key, link := effects.Credentials, effects.Connection
		want := "cleared"
		if row.credentials == "not-started" {
			want = "kept"
		}
		if effects.RecoveryDisposition != want {
			t.Errorf("%s %v recovery: want %s", row.step, row.status, want)
		}
		if row.step == StepKeySaved {
			result.Recovery = &connector.KeyRecovery{}
			if result.Effects().RecoveryDisposition != "held" {
				t.Errorf("%s %v lost key recovery", row.step, row.status)
			}
		}
		if key != row.credentials || link != row.connection {
			t.Errorf("%s %v gave %s and %s, want %s and %s", row.step, row.status, key, link, row.credentials, row.connection)
		}
	}
}
