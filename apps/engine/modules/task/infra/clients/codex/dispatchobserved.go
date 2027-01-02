package codex

import (
	"context"
	"encoding/json"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

// DispatchObserved uses the same producer and RPC effects as Dispatch. The
// pending turn's compact facts are released only AFTER durable exact lineage.
func (c *Client) DispatchObserved(ctx context.Context, input clientport.DispatchObservedParams) (task.Receipt, error) {
	d, progress, record := input.Dispatch, input.Progress, input.Record

	if progress == nil || record == nil {
		return refused("CODEX_TASK_INVALID"), nil
	}
	if d.Intent.Action == task.Message || d.Intent.Action == task.Cancel {
		// A control of the running turn creates no execution dispatch. Preserve
		// the original turn's event sink and acknowledge only its exact ref.
		return c.Dispatch(ctx, d, progress)
	}
	var route *eventRoute
	// Callers hold eventMu; installation happens under the existing dispatch
	// gate, after operation ownership and before the one follow-up effect.
	install := func(ref task.Reference, epoch uint64) {
		identity, _ := json.Marshal(struct {
			Selection selectionclient.Selection
			Operation string
		}{c.selection, d.Intent.OperationID})
		route = &eventRoute{
			dispatch:   clientport.Dispatch{Intent: d.Intent},
			ref:        ref,
			stream:     digest.Of(identity),
			generation: epoch + 1,
			record:     record,
		}
		c.events = route
	}
	lineage := func(ref task.Reference) error {
		if err := publish(progress, ref); err != nil {
			return err
		}
		c.eventMu.Lock()
		defer c.eventMu.Unlock()
		checks, cancel := context.WithTimeout(c.lifetime, callBudget)
		defer cancel()
		if route == nil {
			install(ref, c.connection.epoch.Load())
		}
		if c.events != route || c.connection.epoch.Load()+1 != route.generation || c.guard(checks) != nil {
			return domain.ErrUnknown
		}
		if ref.Complete(task.Codex) {
			// Validate the ENTIRE pending queue before publishing any prefix.
			// A crossed turn remains unknown even if it arrived after valid facts.
			for _, e := range route.queued {
				if e.Reference != ref {
					return domain.ErrIdentity
				}
			}
		}
		route.ref = ref
		if ref.Complete(task.Codex) {
			for _, e := range route.queued {
				if err := route.record(c.lifetime, e); err != nil {
					c.events = nil
					return err
				}
			}
			route.queued = nil
		}
		return nil
	}
	var receipt task.Receipt
	var err error
	if d.Intent.Action == task.Continue {
		receipt, err = c.continueTurn(ctx, d, lineage, func(epoch uint64) {
			c.eventMu.Lock()
			defer c.eventMu.Unlock()
			// Thread is selected, but the new turn is not acknowledged yet.
			// This is staging only; progress receives the complete new ref once.
			install(task.Reference{ThreadID: d.Intent.Expected.ThreadID}, epoch)
		})
	} else {
		receipt, err = c.Dispatch(ctx, d, lineage)
	}
	if err != nil || receipt.State != task.Known {
		c.eventMu.Lock()
		if c.events == route {
			c.events = nil
		}
		c.eventMu.Unlock()
	}
	return receipt, err
}
