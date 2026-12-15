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

type admitView struct {
	ParentOperationID string `json:"parentOperationId"`
	Phase             string `json:"phase"`
	First             bool   `json:"first"`
	StopEffectID      string `json:"stopEffectId"`
	RuntimeID         string `json:"runtimeId"`
	BackendGeneration string `json:"backendGeneration"`
	BuildID           string `json:"buildId"`
}

// admit records the original stop_intent. Only the first admission of an
// operation is a permit for the one original Stop; a replay is refused.
func (a *Adapter) admit() desktop.Method {
	return desktop.Method{Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		if r.OperationID == "" || ipc.ValidateJSON(r.Body) != nil ||
			wire.Validate("ComputerStopAdmitRequest", r.Body) != nil {
			return desktop.InvalidRequest()
		}
		if !a.ready() {
			return nil, workspacect.StoreUnavailable()
		}
		var req journal.StopRequest
		if json.Unmarshal(r.Body, &req) != nil || req.OperationID != r.OperationID {
			return desktop.InvalidRequest()
		}
		entry, first, err := a.owner.Begin(ctx, req)
		if err != nil {
			return outcome(nil, err)
		}
		if !first || entry.Phase != journal.StopEffectIntent {
			return outcome(nil, journal.ErrStopRefused)
		}
		return desktop.Result(admitView{entry.Request.OperationID, string(entry.Phase), true,
			entry.Request.StopEffectID, entry.Request.RuntimeID,
			entry.Request.BackendGeneration, entry.Request.BuildID}, nil)
	}}
}
