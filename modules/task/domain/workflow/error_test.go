package workflow

import "testing"

func TestWorkflowErrorsKeepTheirCodes(t *testing.T) {
	for code, err := range map[string]error{
		"WORKFLOW_INPUT_INVALID":     ErrWorkflowInvalid,
		"WORKFLOW_OUTCOME_UNKNOWN":   ErrWorkflowUnknown,
		"WORKFLOW_IDENTITY_MISMATCH": ErrWorkflowIdentity,
		"WORKFLOW_UNAVAILABLE":       ErrWorkflowUnavailable,
		"WORKFLOW_STATE_REFUSED":     ErrWorkflowState,
	} {
		if err.Error() != code {
			t.Errorf("error %q, want %q", err.Error(), code)
		}
	}
}
