package port

import (
	"errors"
	"testing"

	"github.com/legrch/farol/modules/task/domain/task"
)

func TestClaudeProcessFailureKeepsUnknownOutcome(t *testing.T) {
	for _, tc := range []struct {
		outcome string
		is, not error
	}{
		{"outcome_unknown", task.ErrUnknown, task.ErrState},
		{"refused", task.ErrState, task.ErrUnknown},
		{"", task.ErrState, task.ErrUnknown},
	} {
		var err error = &ClaudeProcessFailure{Code: "CLAUDE_PROCESS_FAILED", Outcome: tc.outcome}
		if !errors.Is(err, tc.is) || errors.Is(err, tc.not) {
			t.Errorf("outcome %q classified as %v", tc.outcome, errors.Unwrap(err))
		}
		if err.Error() != "CLAUDE_PROCESS_FAILED" {
			t.Errorf("diagnostic %q carries more than the code", err.Error())
		}
	}
}
