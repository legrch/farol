package retirement

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/pkg/envelope"
)

// refusal keeps the handoff owner's refusals refused. Its own UNKNOWN and every
// other failure, an answer that does not fit the wire among them, stay unknown.
func refusal(err error) (*envelope.Outcome, error) {
	status, code := "unknown", "NATIVE_RETIREMENT_UNKNOWN"
	var classified domain.HandoffCode
	if errors.As(err, &classified) {
		code = string(classified)
		if classified != domain.ErrHandoffUnknown {
			status = "refused"
		}
	}
	return &envelope.Outcome{
		Status: status,
		Code:   code,
	}, nil
}
