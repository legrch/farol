package workflow

import (
	"errors"
)

var (
	ErrWorkflowInvalid     = errors.New("WORKFLOW_INPUT_INVALID")
	ErrWorkflowUnknown     = errors.New("WORKFLOW_OUTCOME_UNKNOWN")
	ErrWorkflowIdentity    = errors.New("WORKFLOW_IDENTITY_MISMATCH")
	ErrWorkflowUnavailable = errors.New("WORKFLOW_UNAVAILABLE")
	ErrWorkflowState       = errors.New("WORKFLOW_STATE_REFUSED")
)
