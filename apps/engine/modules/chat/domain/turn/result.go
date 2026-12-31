package turn

import (
	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
)

// Result is metadata only. Answer bytes belong to the bounded delivery owner.
// Code is a classified identifier; raw errors, prompts and answers are excluded.
type Result struct {
	ID      string
	Outcome Outcome
	Code    string
}

// Valid checks the metadata shared by the queue and both result stores.
func (r Result) Valid() bool {
	if !opaque.Valid(r.ID) || !code(r.Code) {
		return false
	}
	switch r.Outcome {
	case Completed, Refused, Failed, CancelledOutcome, UnknownOutcome:
		return true
	default:
		return false
	}
}

func (t Turn) Finish(b Binding, result Result) (Turn, error) {
	if !t.matches(b) {
		return t, Correlation
	}
	if !result.Valid() {
		return t, Invalid
	}
	if t.hasResult {
		if t.result == result {
			return t, nil
		}
		return t, Conflict
	}
	if t.phase != Pending && t.phase != Running && t.phase != AwaitingOwner {
		return t, Transition
	}
	switch result.Outcome {
	case Completed:
		if t.phase != Running || !t.accepted || t.callID != "" {
			return t, Transition
		}
		if t.deltaCount == 0 {
			return t, NoDelta
		}
	case UnknownOutcome:
		if !t.question.Sent() {
			return t, Transition
		}
	case CancelledOutcome:
		// Generic provider results cannot prove cancellation/disposal. The current
		// Cancel path preserves the legacy unknown-after-Send policy; a future
		// confirmed cancellation path requires its own correlated evidence API.
		return t, Transition
	case Refused, Failed:
	default:
		return t, Invalid
	}
	t.hasResult, t.result, t.callID = true, result, ""
	t.phase = ResultReady
	if result.Outcome == UnknownOutcome {
		t.phase = Unknown
	}
	return t, nil
}

func (t Turn) Acknowledge(identity Identity, resultID string) (Turn, error) {
	if t.question.Recipient() != Run(identity) || !t.hasResult || resultID != t.result.ID {
		return t, Correlation
	}
	t.acknowledged = true
	if t.phase == ResultReady {
		t.phase = Delivered
	}
	// An acknowledged unknown remains unknown, never idle or reusable.
	return t, nil
}
