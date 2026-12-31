package turn

import (
	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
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
		return t, domain.ErrTurnCorrelation
	}
	if !result.Valid() {
		return t, domain.ErrTurnInvalid
	}
	if t.hasResult {
		if t.result == result {
			return t, nil
		}
		return t, domain.ErrTurnConflict
	}
	if t.phase != Pending && t.phase != Running && t.phase != AwaitingOwner {
		return t, domain.ErrTurnTransition
	}
	switch result.Outcome {
	case Completed:
		if t.phase != Running || !t.accepted || t.callID != "" {
			return t, domain.ErrTurnTransition
		}
		if t.deltaCount == 0 {
			return t, domain.ErrTurnNoDelta
		}
	case UnknownOutcome:
		if !t.question.Sent() {
			return t, domain.ErrTurnTransition
		}
	case CancelledOutcome:
		// Generic provider results cannot prove cancellation/disposal. The current
		// Cancel path preserves the legacy unknown-after-Send policy; a future
		// confirmed cancellation path requires its own correlated evidence API.
		return t, domain.ErrTurnTransition
	case Refused, Failed:
	default:
		return t, domain.ErrTurnInvalid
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
		return t, domain.ErrTurnCorrelation
	}
	t.acknowledged = true
	if t.phase == ResultReady {
		t.phase = Delivered
	}
	// An acknowledged unknown remains unknown, never idle or reusable.
	return t, nil
}
