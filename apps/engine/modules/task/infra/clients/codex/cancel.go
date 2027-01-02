package codex

import (
	"context"
	"encoding/json"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

// Cancel asks the vendor to interrupt one exact active turn, once. A known
// receipt means the request was acknowledged: the turn is still reported as
// running, and only an observation says how it ended.
func (c *Client) Cancel(parent context.Context, d clientport.Dispatch, progress func(task.Reference) error) (task.Receipt, error) {
	if !selectionclient.ValidInterrupt(c.interrupt, c.selection) {
		return refused("TASK_CONTROL_NOT_QUALIFIED"), domain.ErrUnsupported
	}
	i := d.Intent
	receipt, err := c.control(parent, d, progress, turnControl{
		valid:  i.Action == task.Cancel && d.Message == "",
		method: "turn/interrupt",
		params: map[string]any{
			"threadId": i.Expected.ThreadID,
			"turnId":   i.Expected.TurnID,
		},
		// The vendor answers with an empty object: the matching reply is all.
		acknowledged: func(map[string]json.RawMessage) bool { return true },
	})
	receipt.CancelRequested = receipt.State == task.Known
	return receipt, err
}
