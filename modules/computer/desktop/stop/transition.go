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

type transitionBody struct {
	ParentOperationID string                       `json:"parentOperationId"`
	Phase             journal.StopPhase            `json:"phase"`
	Closure           *journal.StopClosure         `json:"closure,omitempty"`
	SettingsIntent    *journal.StopSettingsPlan    `json:"settingsIntent,omitempty"`
	SettingsAck       *journal.StopSettingsReceipt `json:"settingsAck,omitempty"`
	CleanupAck        *journal.StopCleanupReceipt  `json:"cleanupAck,omitempty"`
}

type transitionView struct {
	ParentOperationID string `json:"parentOperationId"`
	Phase             string `json:"phase"`
	Delivery          string `json:"delivery"`
}

// transition records exactly one next phase of the original Stop. It is its
// own effect, so its operation identity is never the parent's.
func (a *Adapter) transition() desktop.Method {
	return desktop.Method{Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		if r.OperationID == "" || ipc.ValidateJSON(r.Body) != nil ||
			wire.Validate("ComputerStopAdvanceRequest", r.Body) != nil {
			return desktop.InvalidRequest()
		}
		if !a.ready() {
			return nil, workspacect.StoreUnavailable()
		}
		var req transitionBody
		if json.Unmarshal(r.Body, &req) != nil || req.ParentOperationID == r.OperationID {
			return desktop.InvalidRequest()
		}
		entry, err := a.owner.Advance(ctx, req.ParentOperationID, req.Phase,
			req.Closure, req.SettingsIntent, req.SettingsAck, req.CleanupAck)
		if err != nil {
			return outcome(nil, err)
		}
		return desktop.Result(transitionView{entry.Request.OperationID, string(entry.Phase), "not_recorded"}, nil)
	}}
}
