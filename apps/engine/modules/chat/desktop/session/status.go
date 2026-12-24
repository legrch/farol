package session

import (
	"context"
	"encoding/json"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

func status(interrupted bool) envelope.Method {
	return envelope.Method{Handle: func(_ context.Context, request envelope.Request) (*envelope.Outcome, error) {
		if request.OperationID != "" || wire.Validate("Empty", request.Body) != nil {
			return envelope.InvalidRequest()
		}
		raw, err := json.Marshal(wire.CoreFreshStatus{InterruptedCommand: interrupted})
		return &envelope.Outcome{Status: "ok", Data: raw}, err
	}}
}
