package audit

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"
)

// A line an earlier build wrote is that build's record of what happened: a code
// the vocabulary has since lost must not hide it.
func TestALineWithARetiredCodeKeepsWhatItSaysHappened(t *testing.T) {
	for _, code := range []string{
		"FAROL_GO_OUTCOME_UNKNOWN", "chat_caller_delivery_lost", "AGENT_OUTCOME_UNKNOWN",
		"UPDATE_FORWARD_ONLY", "INSTALLED_UPDATE_PREDECESSOR_STATE_UNQUALIFIED",
		"AGENT_ALREADY_RUNNING", "AGENT_ASSIGNMENT_OUTCOME_UNKNOWN", "CODEX_HOST_TASK_IN_PROGRESS",
	} {
		for name, in := range map[string]map[string]any{
			"first":     valid(),
			"execution": execution(),
		} {
			in["code"], in["outcome"] = code, "unknown"
			entry, ok := stored(t, in)
			if !ok || entry.Outcome != "unknown" || entry.Code == nil || *entry.Code != unmapped {
				t.Fatal(code, name, ok, entry.Outcome, entry.Code)
			}
		}
		in := valid()
		in["code"] = code
		if at, ok := Time(fields.Marshal(in)); !ok || at != 1 {
			t.Error(code, "retention cannot date the line")
		}
	}
}

// No build writes a retired code again.
func TestNoNewRowTakesARetiredCode(t *testing.T) {
	for _, code := range []string{"FAROL_GO_OUTCOME_UNKNOWN", "UPDATE_FORWARD_ONLY", "INSTALLED_UPDATE_PREDECESSOR_STATE_UNQUALIFIED"} {
		in := valid()
		in["code"] = code
		if _, ok := Recorded(fields.Marshal(in), nil, nil); ok {
			t.Error(code, "recorded")
		}
	}
}
