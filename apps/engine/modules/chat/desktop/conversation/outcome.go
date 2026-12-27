package conversation

import (
	"errors"

	conversationct "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	"github.com/legrch/farol/pkg/envelope"
)

// outcome maps a classified history failure to its closed desktop code. Only an
// invalid or refused handoff is refused; every other failure, classified or
// not, stays unknown rather than retryable.
func outcome(shape string, value any, err error) (*envelope.Outcome, error) {
	if err == nil {
		return envelope.ShapedResult(shape, value, nil)
	}
	status, code := "unknown", "CHAT_HISTORY_UNAVAILABLE"
	var failure *conversationct.Failure
	if errors.As(err, &failure) {
		code = failure.Code
		if code == "CHAT_HANDOFF_INVALID" || code == "CHAT_HANDOFF_REFUSED" {
			status = "refused"
		}
	}
	return &envelope.Outcome{Status: status, Code: code}, nil
}
