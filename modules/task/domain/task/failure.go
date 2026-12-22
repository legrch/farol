package task

// Classified selected-process failure; no provider payload enters diagnostics.
type ClaudeProcessFailure struct{ Code, Outcome, Retry string }

func (e *ClaudeProcessFailure) Error() string { return e.Code }

func (e *ClaudeProcessFailure) Unwrap() error {
	if e.Outcome == "outcome_unknown" {
		return ErrUnknown
	}
	return ErrState
}
