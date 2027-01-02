package codex

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"strings"
	"sync/atomic"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	catalogueclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/catalogue"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
	"github.com/legrch/farol/pkg/fields"
)

// steerWitness exists only inside the original dispatch gate of a steer or an
// interrupt. A terminal notice invalidates its exact target while qualification
// or the pre-write hook awaits. It is neither persistent admission nor a
// substitute for the vendor turn precondition.
type steerWitness struct {
	ref    task.Reference
	closed atomic.Bool
}

// Message steers one exact active vendor turn through the existing Task owner.
// The trusted handoff schema selection covers turn/steer and its expectedTurnId
// precondition; unlike Continue, it needs no descending-history schema witness.
func (c *Client) Message(parent context.Context, d clientport.Dispatch, progress func(task.Reference) error) (task.Receipt, error) {
	if !c.selection.FullShell || c.selection.StopOnly {
		return refused("TASK_CONTROL_NOT_QUALIFIED"), domain.ErrUnsupported
	}
	i := d.Intent
	params := map[string]any{
		"threadId":       i.Expected.ThreadID,
		"expectedTurnId": i.Expected.TurnID,
		"input": []any{map[string]any{
			"type": "text",
			"text": d.Message,
		}},
	}
	// Named as a start is, so that FindSteering can tell a message whose reply was lost.
	if selectionclient.ValidMessage(c.message, c.selection) {
		nameMessage(params, i)
	}
	return c.control(parent, d, progress, turnControl{
		valid:        i.Action == task.Message && task.Text(d.Message, 8192) && strings.TrimSpace(d.Message) != "",
		method:       "turn/steer",
		params:       params,
		acknowledged: func(m map[string]json.RawMessage) bool { return fields.Equals(m, "turnId", i.Expected.TurnID) },
	})
}

// turnControl is what one control of a running turn does not share with another.
type turnControl struct {
	valid        bool // action and message rule of this control
	method       string
	params       map[string]any
	acknowledged func(map[string]json.RawMessage) bool
}

// control sends one mutation at the exact active turn of an admitted intent:
// one write, no retry, and unknown once anything may have been sent. The
// receipt says only that the vendor acknowledged it, never that the turn ended.
func (c *Client) control(parent context.Context, d clientport.Dispatch, progress func(task.Reference) error, t turnControl) (task.Receipt, error) {
	ctx, leave, err := c.enter(parent)
	if err != nil {
		return refused("CODEX_TASK_UNAVAILABLE"), nil
	}
	defer leave()
	i := d.Intent
	if !t.valid || !task.ID(i.OperationID) || !task.ID(i.TaskID) || !task.ID(i.Digest) ||
		i.Binding != c.selection.Binding || !i.Parent.Valid() || !i.Admission.Valid() || i.Admission.TaskID != i.TaskID ||
		!i.Expected.Complete(task.Codex) || !codex.Identifier(i.Expected.ThreadID) || !codex.Identifier(i.Expected.TurnID) || progress == nil {
		return refused("CODEX_TASK_INVALID"), nil
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return refused("CODEX_TASK_INVALID"), nil
	}
	fingerprint := sha256.Sum256(raw)
	if old, ok := c.used[i.OperationID]; ok {
		if old != fingerprint {
			return refused("CODEX_OPERATION_CONFLICT"), nil
		}
		return unknown(i.Expected), nil
	}
	if c.blocked {
		return unknown(i.Expected), nil
	}
	if len(c.used) >= maxOperations {
		return refused("CODEX_OPERATION_CAPACITY"), nil
	}
	// The owning journal has already persisted the intent. Retain the shared
	// bounded local fence before all awaited qualification and history reads.
	c.used[i.OperationID] = fingerprint
	if c.dispatchRecheck == nil {
		c.blocked = true
		return unknown(i.Expected), nil
	}
	witness := &steerWitness{ref: i.Expected}
	// The end may have been reported while nothing controlled the turn, and the
	// vendor's history can lag behind that report.
	c.eventMu.Lock()
	witness.closed.Store(c.ended == i.Expected)
	c.steer.Store(witness)
	c.eventMu.Unlock()
	defer c.steer.CompareAndSwap(witness, nil)
	// A stop proves its thread and its turn, under any selection, and a message the
	// model, project and folder too. A thread that changed one of them would refuse
	// every stop, for good, while Codex runs the turn.
	stops := i.Action == task.Cancel
	member := func() error {
		if stops {
			_, err := namedThread(ctx, c.rpc, i.Expected.ThreadID)
			return err
		}
		return readThread(ctx, c.rpc, i.Binding, i.Expected.ThreadID)
	}
	active := c.activeTurn
	if stops {
		active = c.runningTurn
	}
	qualified, err := c.qualifyFor(ctx, !stops)
	if err != nil {
		return refused("CODEX_SELECTION_UNAVAILABLE"), nil
	}
	if err := member(); err != nil {
		return refused("CODEX_PARENT_MISMATCH"), nil
	}
	if !active(ctx, i.Expected) || witness.closed.Load() {
		return refused("CODEX_ACTIVE_TURN_REQUIRED"), nil
	}
	// History pages await provider IO. Recheck the same thread's selected
	// membership after them, within the original budget and account witness.
	// This is a point-in-time check; the vendor offers no remote project CAS.
	if err := member(); err != nil {
		return refused("CODEX_PARENT_MISMATCH"), nil
	}
	if err := c.current(ctx, qualified.epoch); err != nil {
		return refused(codex.SelectionChanged), nil
	}
	uncertain := func() (task.Receipt, error) { c.blocked = true; return unknown(i.Expected), nil }
	// Every error from the first byte on is uncertain. No RPC error, missing
	// ACK or callback failure attests that the vendor did not accept the control.
	m, err := c.mutationRPC(ctx, t.method, t.params, i, qualified)
	if err != nil {
		return c.unanswered(err, i, i.Expected)
	}
	if !t.acknowledged(m) {
		return uncertain()
	}
	if err := publish(progress, i.Expected); err != nil {
		return uncertain()
	}
	if err := c.current(ctx, qualified.epoch); err != nil {
		return uncertain()
	}
	// Running describes this nonterminal control acknowledgement only. A turn
	// may already have completed after accepting the control; only Observe and
	// the original execution-event owner can provide that terminal evidence.
	return task.Receipt{
		State:     task.Known,
		Reference: i.Expected,
		Lifecycle: task.Running,
	}, nil
}

func (c *Client) steerCurrent(ref task.Reference) error {
	witness := c.steer.Load()
	if witness == nil || witness.ref != ref || witness.closed.Load() {
		return domain.ErrUnknown
	}
	return nil
}

// activeTurn establishes a unique active target through bounded vendor pages.
// The vendor expectedTurnId precondition is still required after this read.
func (c *Client) activeTurn(ctx context.Context, ref task.Reference) bool {
	var cursor any
	cursors := map[string]bool{}
	ids := map[string]bool{}
	active := ""
	for page := 0; page < catalogueclient.MaxPages; page++ {
		m, err := c.rpc(ctx, "thread/turns/list", map[string]any{
			"threadId":  ref.ThreadID,
			"cursor":    cursor,
			"limit":     catalogueclient.PageSize,
			"itemsView": "notLoaded",
		})
		if err != nil {
			return false
		}
		rows, ok := fields.Array(m, "data", catalogueclient.PageSize)
		if !ok {
			return false
		}
		for _, raw := range rows {
			row, err := fields.Parse(raw)
			id, haveID := fields.Text(row, "id")
			lifecycle, valid := turnLifecycle(row)
			if err != nil || !haveID || !codex.Identifier(id) || ids[id] || !valid {
				return false
			}
			ids[id] = true
			if lifecycle == task.Running {
				if active != "" {
					return false
				}
				active = id
			}
		}
		nextCursor, done, valid := fields.Next(m)
		if !valid {
			return false
		}
		if done {
			return active == ref.TurnID
		}
		if cursors[nextCursor] {
			return false
		}
		cursors[nextCursor] = true
		cursor = nextCursor
	}
	return false
}

// runningTurn finds the one turn in the vendor's pages and says whether it runs. In
// one thread one turn runs, so a newer one that does proves that this one has ended,
// whatever is listed of it. An older one proves nothing: this one began after it, and
// history can lag for good. Only the follow-up witness covers the newest-first order.
// Without it no age is known and another running turn says nothing, nor does a turn
// that this client cannot read: a stop is never refused for good over either.
func (c *Client) runningTurn(ctx context.Context, ref task.Reference) bool {
	ordered := selectionclient.ValidFollowup(c.followup, c.selection)
	var cursor any
	for range catalogueclient.MaxPages {
		params := map[string]any{
			"threadId":  ref.ThreadID,
			"cursor":    cursor,
			"limit":     catalogueclient.PageSize,
			"itemsView": "notLoaded",
		}
		if ordered {
			params["sortDirection"] = "desc"
		}
		m, err := c.rpc(ctx, "thread/turns/list", params)
		if err != nil {
			return false
		}
		rows, ok := fields.Array(m, "data", catalogueclient.PageSize)
		if !ok {
			return false
		}
		for _, raw := range rows {
			row, err := fields.Parse(raw)
			id, named := fields.Text(row, "id")
			if err != nil || !named || !codex.Identifier(id) {
				continue
			}
			lifecycle, valid := turnLifecycle(row)
			running := valid && lifecycle == task.Running
			if id == ref.TurnID {
				return running
			}
			if ordered && running {
				return false
			}
		}
		nextCursor, done, valid := fields.Next(m)
		if done || !valid {
			return false
		}
		cursor = nextCursor
	}
	return false
}
