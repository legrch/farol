package codex

import (
	"context"
	"encoding/json"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/pkg/fields"
)

type eventRoute struct {
	dispatch   clientport.Dispatch
	ref        task.Reference
	stream     string
	generation uint64
	sequence   uint64
	record     func(context.Context, task.ExecutionEvent) error
	queued     []task.ExecutionEvent
}

func (c *Client) notification(m map[string]json.RawMessage) error {
	c.eventMu.Lock()
	defer c.eventMu.Unlock()
	if err := c.steerNotification(m); err != nil {
		return err
	}
	route := c.events
	if route == nil {
		return nil
	}
	method, _ := fields.Text(m, "method")
	switch method {
	case "turn/started", "turn/completed", "item/started", "item/completed", "turn/plan/updated":
	default:
		return nil
	}
	params, ok := fields.Object(m, "params")
	if !ok {
		return domain.ErrProxyProtocol
	}
	if !fields.Equals(params, "threadId", route.ref.ThreadID) {
		return nil
	}
	turnID, _ := fields.Text(params, "turnId")
	if method == "turn/started" || method == "turn/completed" {
		turn, ok := fields.Object(params, "turn")
		if !ok {
			return domain.ErrProxyProtocol
		}
		turnID, _ = fields.Text(turn, "id")
	}
	if !codex.Identifier(turnID) {
		return domain.ErrProxyProtocol
	}
	if route.dispatch.Intent.Action == task.Continue && turnID == route.dispatch.Intent.Expected.TurnID {
		return nil // Delayed parent traffic never enters the new stream/queue.
	}
	if route.ref.TurnID != "" && turnID != route.ref.TurnID {
		return nil
	}
	// Every grant check of one event shares one call budget, as eventMu is held
	// over them and a control of the turn waits for it.
	checks, cancel := context.WithTimeout(c.lifetime, callBudget)
	defer cancel()
	if c.connection.epoch.Load()+1 != route.generation || c.guard(checks) != nil {
		return domain.ErrUnknown
	}
	// Project to compact fields BEFORE encoding; large/private tool bodies and
	// reasoning/transcript content never enter the queue or persistence sink.
	projected := map[string]any{
		"threadId": route.ref.ThreadID,
		"turnId":   turnID,
	}
	switch method {
	case "turn/started", "turn/completed":
		turn, _ := fields.Object(params, "turn")
		projected["turn"] = map[string]any{
			"id":     turnID,
			"status": turn["status"],
		}
	case "item/started", "item/completed":
		item, ok := fields.Object(params, "item")
		if !ok {
			return domain.ErrProxyProtocol
		}
		projected["item"] = map[string]any{
			"id":       item["id"],
			"type":     item["type"],
			"status":   item["status"],
			"exitCode": item["exitCode"],
		}
	case "turn/plan/updated":
		steps, ok := fields.Array(params, "plan", 128)
		if !ok {
			return domain.ErrProxyProtocol
		}
		plan := []any{}
		for _, raw := range steps {
			step, err := fields.Parse(raw)
			if err != nil {
				return domain.ErrProxyProtocol
			}
			plan = append(plan, map[string]any{"status": step["status"]})
		}
		projected["plan"] = plan
	}
	raw, err := json.Marshal(map[string]any{
		"method": method,
		"params": projected,
	})
	if err != nil {
		return domain.ErrProxyProtocol
	}
	route.sequence++
	selected := providerclient.CodexEventSelection{
		Binding:    c.selection.Binding,
		RunID:      route.dispatch.Intent.TaskID,
		DispatchID: route.dispatch.Intent.OperationID,
		StreamID:   route.stream,
		Generation: route.generation,
		Reference: task.Reference{
			ThreadID: route.ref.ThreadID,
			TurnID:   turnID,
		},
	}
	granted := func(_ context.Context, b task.Binding) error {
		if err := c.recheck(checks, b); err != nil {
			return err
		}
		return checks.Err() // An answer after the budget is no grant.
	}
	mapper, err := providerclient.NewCodexEvents(selected, granted, func(ctx context.Context, e task.ExecutionEvent) error {
		if !route.ref.Complete(task.Codex) {
			if len(route.queued) >= task.EventCapacity {
				return domain.ErrUnavailable
			}
			route.queued = append(route.queued, e)
			return nil
		}
		return route.record(ctx, e)
	}, func() uint64 {
		value := c.now().UnixMilli()
		if value <= 0 {
			return 0
		}
		return uint64(value)
	})
	if err != nil {
		return err
	}
	return mapper.Record(c.lifetime, route.sequence, raw)
}

// Caller holds eventMu. This transient value-only check does not replace or
// reassign the original execution route, and retains no more than the last
// ended reference. Only a running control refuses a malformed report.
func (c *Client) steerNotification(m map[string]json.RawMessage) error {
	if !fields.Equals(m, "method", "turn/completed") {
		return nil
	}
	witness := c.steer.Load()
	params, ok := fields.Object(m, "params")
	if !ok {
		if witness != nil {
			return domain.ErrProxyProtocol
		}
		return nil
	}
	threadID, _ := fields.Text(params, "threadId")
	turn, ok := fields.Object(params, "turn")
	id, haveID := fields.Text(turn, "id")
	if !ok || !haveID || !codex.Identifier(id) {
		if witness != nil && threadID == witness.ref.ThreadID {
			return domain.ErrProxyProtocol
		}
		return nil
	}
	c.ended = task.Reference{
		ThreadID: threadID,
		TurnID:   id,
	}
	if witness != nil && witness.ref == c.ended {
		witness.closed.Store(true)
	}
	return nil
}
