package connector

import (
	"context"
	"encoding/json"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

// close is reachable only on the inherited host pipe.
func (a Session) close(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
	if r.OperationID == "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("ComputerConnectorClose", r.Body) != nil {
		return desktop.InvalidRequest()
	}
	var body wire.ComputerConnectorClose
	if json.Unmarshal(r.Body, &body) != nil {
		return desktop.InvalidRequest()
	}
	value, err := a.Close(ctx, r.OperationID, body)
	return desktop.Result(value, err)
}
