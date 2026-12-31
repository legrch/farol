package archive

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	"github.com/legrch/farol/pkg/envelope"
)

// failed maps a classified archive failure to its closed desktop code and keeps
// every unclassified one, or an answer that fails its own shape, unavailable
// rather than refused.
func failed(err error) (*envelope.Outcome, error) {
	code := archive.Unavailable
	errors.As(err, &code)
	status := "unavailable"
	if code == archive.Invalid || code == archive.Refused {
		status = "refused"
	}
	return &envelope.Outcome{Status: status, Code: string(code)}, nil
}
