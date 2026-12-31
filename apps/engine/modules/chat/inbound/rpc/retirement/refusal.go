package retirement

import (
	"errors"

	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/pkg/envelope"
)

// refusal keeps the handoff owner's refusals refused. Its own UNKNOWN and every
// other failure, an answer that does not fit the wire among them, stay unknown.
func refusal(err error) (*envelope.Outcome, error) {
	status, code := "unknown", "NATIVE_RETIREMENT_UNKNOWN"
	var classified domainhandoff.Code
	if errors.As(err, &classified) {
		code = string(classified)
		if classified != domainhandoff.Unknown {
			status = "refused"
		}
	}
	return &envelope.Outcome{Status: status, Code: code}, nil
}
