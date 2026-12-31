package history

import (
	"context"
	"errors"

	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// refusal maps a classified history failure to its closed desktop code. Only an
// invalid or refused handoff is refused; every other failure of the reader,
// classified or not, stays unknown rather than retryable. An answer that does
// not fit the wire and a caller that left stay errors.
func refusal(err error) (*envelope.Outcome, error) {
	if errors.Is(err, invocation.ErrAnswer) || errors.Is(err, context.Canceled) {
		return nil, err
	}
	status, code := "unknown", "CHAT_HISTORY_UNAVAILABLE"
	var classified domainhandoff.Code
	if errors.As(err, &classified) {
		code = string(classified)
		if classified == domainhandoff.Invalid || classified == domainhandoff.Refused {
			status = "refused"
		}
	}
	return &envelope.Outcome{Status: status, Code: code}, nil
}
