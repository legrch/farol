package verdict

import "testing"

func TestOnlyAnUnconfirmedProofIsUnknown(t *testing.T) {
	for code, want := range map[string]string{
		"CODEX_HOST_TASK_SOURCE_UNCONFIRMED": "unknown",
		"CODEX_HOST_TASK_SOURCE_CHANGED":     "refused",
		"CODEX_HOST_MESSAGE_UNAVAILABLE":     "refused",
		"CODEX_HOST_COMPACTION_UNAVAILABLE":  "refused",
	} {
		if got := SchemaRefused(code); got != want {
			t.Error(code, got)
		}
	}
}

func TestSettledIsTheDesktopsReadingOfACode(t *testing.T) {
	for name, row := range map[string]struct {
		code    string
		lost    bool
		outcome string
		written string
	}{
		"done":              {outcome: "done"},
		"lost without code": {lost: true, outcome: "unknown"},
		"refused":           {code: "CONNECTOR_STOP_REQUIRED", outcome: "refused", written: "CONNECTOR_STOP_REQUIRED"},
		"failed":            {code: "CONNECTOR_START_FAILED", outcome: "failed", written: "CONNECTOR_START_FAILED"},
		"pending":           {code: "CONNECTOR_ALREADY_RUNNING", outcome: "pending", written: "CONNECTOR_ALREADY_RUNNING"},
		"unknown":           {code: "CONNECTOR_STOP_UNCONFIRMED", outcome: "unknown", written: "CONNECTOR_STOP_UNCONFIRMED"},
		"lost outranks": {
			code:    "CONNECTOR_START_FAILED",
			lost:    true,
			outcome: "unknown",
			written: "CONNECTOR_START_FAILED",
		},
		"a done code failed": {code: "completed", outcome: "unknown", written: "completed"},
		"no such code":       {code: "NOT_A_CODE", outcome: "unknown", written: "OPERATION_CODE_UNMAPPED"},
	} {
		t.Run(name, func(t *testing.T) {
			outcome, written := Settled(row.code, row.lost)
			if outcome != row.outcome || written != row.written {
				t.Fatal(outcome, written)
			}
		})
	}
}
