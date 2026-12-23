package connector

import "testing"

func TestApplyAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "apply", func(settings Settings, input struct {
		Next          Settings `json:"next"`
		ProvenPending bool     `json:"provenPending"`
	}) (Delta, error) {
		return Apply(settings, input.Next, input.ProvenPending)
	})
}

// No rule may settle an unknown process: over every row that starts with one,
// the saved runtime stays and the unknown flag is not cleared.
func TestNoRuleSettlesAnUnknownProcess(t *testing.T) {
	covered := 0
	for _, row := range recordRows(t) {
		if !row.Settings.Connector.runtimeUnknown() || row.Op == "invalidate" || row.Op == "retain" {
			continue
		}
		covered++
		answer := row.Answer.(map[string]any)
		delta, changed := answer["delta"].(map[string]any)
		if !changed {
			continue
		}
		if connector, ok := delta["connector"].(map[string]any); ok {
			if _, moved := connector["runtime"]; moved {
				t.Errorf("%s moves an unknown runtime", row.Name)
			}
		}
		if connect, ok := delta["connect"].(map[string]any); ok &&
			row.Settings.Connect.OutcomeUnknown && connect["outcomeUnknown"] != true {
			t.Errorf("%s clears the unknown flag", row.Name)
		}
	}
	if covered < 15 {
		t.Fatalf("only %d rows start unknown", covered)
	}
}
