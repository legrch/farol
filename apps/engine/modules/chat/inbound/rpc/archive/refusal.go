package archive

import (
	"errors"

	archivesvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	"github.com/legrch/farol/pkg/envelope"
)

// failed maps a classified archive failure to its closed desktop code and keeps
// every unclassified one, or an answer that fails its own shape, unavailable
// rather than refused.
func failed(err error) (*envelope.Outcome, error) {
	code := archivesvc.Unavailable
	errors.As(err, &code)
	status := "unavailable"
	if code == archivesvc.Invalid || code == archivesvc.Refused {
		status = "refused"
	}
	return &envelope.Outcome{
		Status: status,
		Code:   string(code),
	}, nil
}
