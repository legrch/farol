package session

import "github.com/legrch/farol/apps/engine/modules/chat/domain"

// TurnOver says of the code a session is blocked with that only a completed
// turn gives it: nothing of that summary is still running.
func TurnOver(code string) bool {
	switch code {
	case domain.ErrCheckpointContentInvalid.Error(), domain.ErrCheckpointContentOversized.Error(), domain.ErrCheckpointQuestionsOverflow.Error(),
		"SUMMARY_CHECKPOINT_REFUSED", "SUMMARY_SOURCE_CURSOR_MISSING", "CONTEXT_SUMMARY_CLEANUP_FAILED":
		return true
	}
	return false
}

// SendEnd is what a stored session says of the send of one summary.
type SendEnd int

const (
	// SendOpen: the summary may still be running.
	SendOpen SendEnd = iota
	// SendReceived: its result was received.
	SendReceived
	// SendToConclude: its turn is over, and its records are still to be removed.
	SendToConclude
)

// SendEnd says how far the send of operation is over.
func (s Session) SendEnd(operation string) SendEnd {
	if s.Operation == nil || s.Operation.OperationID != operation {
		return SendOpen
	}
	if s.Phase == Blocked && s.BlockedCode != nil && TurnOver(*s.BlockedCode) {
		return SendToConclude
	}
	if s.Operation.SummaryDispatch == ResultReceived {
		return SendReceived
	}
	return SendOpen
}
