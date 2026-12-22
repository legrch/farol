package settings

import (
	"context"
	"encoding/json"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

// Authority is the desktop route of the owner's authority publication and its
// deactivation. It creates no Chat, mutation, process, connector or Task
// capability.
type Authority struct {
	OwnerID, ComputerID string
	Deactivate          func(context.Context, string) (*wire.ComputerAuthorityDeactivateResponse, error)
	Publish             func(context.Context, string, wire.ComputerAuthorityPublishRequest) (*wire.ComputerAuthorityPublication, error)
}

// Methods names the two publication methods. Neither is concurrent.
func (a Authority) Methods() map[string]desktop.Method {
	return map[string]desktop.Method{
		"computer.authority.deactivate": {Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			if r.OperationID == "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("ComputerAuthorityDeactivateRequest", r.Body) != nil {
				return desktop.InvalidRequest()
			}
			value, err := a.Deactivate(ctx, r.OperationID)
			return desktop.Result(value, err)
		}},
		"computer.authority.publish": {Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			if r.OperationID == "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("ComputerAuthorityPublishRequest", r.Body) != nil {
				return desktop.InvalidRequest()
			}
			var body wire.ComputerAuthorityPublishRequest
			if json.Unmarshal(r.Body, &body) != nil {
				return desktop.InvalidRequest()
			}
			// Reject the closed existing projection before either root claim or native IO.
			if _, err := ParseApproval(body.Approval, a.OwnerID, a.ComputerID); err != nil {
				return desktop.InvalidRequest()
			}
			value, err := a.Publish(ctx, r.OperationID, body)
			return desktop.Result(value, err)
		}},
	}
}
