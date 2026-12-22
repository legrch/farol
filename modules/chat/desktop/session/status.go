package session

import (
	"context"
	"encoding/json"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

func status(interrupted bool) desktop.Method {
	return desktop.Method{Handle: func(_ context.Context, request desktop.Request) (*desktop.Outcome, error) {
		if request.OperationID != "" || wire.Validate("Empty", request.Body) != nil {
			return desktop.InvalidRequest()
		}
		raw, err := json.Marshal(wire.CoreFreshStatus{InterruptedCommand: interrupted})
		return &desktop.Outcome{Status: "ok", Data: raw}, err
	}}
}
