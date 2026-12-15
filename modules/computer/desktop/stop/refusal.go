package stop

import (
	"context"
	"encoding/json"

	wire "github.com/legrch/farol/gen/desktop/v1"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	journal "github.com/legrch/farol/modules/computer/domain/journal"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

type refusalBody struct {
	ParentOperationID string `json:"parentOperationId"`
}

type refusalView struct {
	ParentOperationID string `json:"parentOperationId"`
	Phase             string `json:"phase"`
}

// refusal ends an admitted Stop that was never dispatched. Like a transition it
// is its own effect, so its operation identity is never the parent's.
func (a *Adapter) refusal() desktop.Method {
	return desktop.Method{Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		if r.OperationID == "" || ipc.ValidateJSON(r.Body) != nil ||
			wire.Validate("ComputerStopRefuseRequest", r.Body) != nil {
			return desktop.InvalidRequest()
		}
		if !a.ready() {
			return nil, workspacect.StoreUnavailable()
		}
		var req refusalBody
		if json.Unmarshal(r.Body, &req) != nil || req.ParentOperationID == r.OperationID {
			return desktop.InvalidRequest()
		}
		if err := a.owner.RefuseBeforeStop(ctx, req.ParentOperationID); err != nil {
			return outcome(nil, err)
		}
		return desktop.Result(refusalView{req.ParentOperationID, string(journal.StopRefusedBeforeDispatch)}, nil)
	}}
}
