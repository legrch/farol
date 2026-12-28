package archive

import (
	"errors"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	"github.com/legrch/farol/pkg/envelope"
)

// failed maps a classified archive failure to its closed desktop code and keeps
// every unclassified one, or an answer that fails its own shape, unavailable
// rather than refused.
func failed(err error) (*envelope.Outcome, error) {
	code := app.Unavailable
	errors.As(err, &code)
	status := "unavailable"
	if code == app.Invalid || code == app.Refused {
		status = "refused"
	}
	return &envelope.Outcome{Status: status, Code: string(code)}, nil
}
