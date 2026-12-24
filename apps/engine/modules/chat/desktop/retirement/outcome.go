package retirement

import (
	"encoding/json"
	"errors"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// outcome keeps the handoff owner's refusals refused. Its own UNKNOWN and every
// unclassified failure stay unknown, and a success that fails its wire shape is
// an error, never an answer.
func outcome(shape string, value any, err error) (*desktop.Outcome, error) {
	if err != nil {
		status, code := "unknown", "NATIVE_RETIREMENT_UNKNOWN"
		var classified app.Code
		if errors.As(err, &classified) {
			code = string(classified)
			if classified != app.Unknown {
				status = "refused"
			}
		}
		return &desktop.Outcome{Status: status, Code: code}, nil
	}
	raw, err := json.Marshal(value)
	if err != nil || wire.Validate(shape, raw) != nil {
		return nil, app.Unknown
	}
	return &desktop.Outcome{Status: "ok", Data: raw}, nil
}
