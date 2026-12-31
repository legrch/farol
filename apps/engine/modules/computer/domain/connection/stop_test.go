package connection

import "testing"

func TestOnlyTheCodesAStopSpeaksForAreWithdrawn(t *testing.T) {
	for code, want := range map[string]bool{
		"CONNECTOR_EARLIER_CLIENT_ENDING":   true,
		"CONNECTOR_RUNTIME_OUTCOME_UNKNOWN": true,
		"CONNECTOR_START_FAILED":            true,
		"CONNECTOR_STOP_UNCONFIRMED":        false,
		"":                                  false,
	} {
		if got := Withdrawn(code); got != want {
			t.Error(code, got)
		}
	}
}
