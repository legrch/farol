package codex

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"strings"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
	"github.com/legrch/farol/pkg/fields"
)

// Continue starts one new vendor turn after the exact latest parent, however it
// ended: completed, failed or interrupted.
// The owning Task service must first persist a new intent with higher-epoch
// admission and a new Farol turn. This producer never mints or advances either.
func (c *Client) Continue(parent context.Context, d clientport.Dispatch, progress func(task.Reference) error) (task.Receipt, error) {
	return c.continueTurn(parent, d, progress, nil)
}

// prepare stages observed follow-up metadata inside the same dispatch gate. It
// never publishes a partial new lineage or makes a second provider call.
func (c *Client) continueTurn(parent context.Context, d clientport.Dispatch, progress func(task.Reference) error, prepare func(uint64)) (task.Receipt, error) {
	if !c.selection.FullShell || !selectionclient.ValidFollowup(c.followup, c.selection) {
		return refused("TASK_CONTROL_NOT_QUALIFIED"), domain.ErrUnsupported
	}
	ctx, leave, err := c.enter(parent)
	if err != nil {
		return refused("CODEX_TASK_UNAVAILABLE"), nil
	}
	defer leave()
	i := d.Intent
	if i.Action != task.Continue || !task.ID(i.OperationID) || !task.ID(i.TaskID) || !task.ID(i.Digest) ||
		i.Binding != c.selection.Binding || !i.Parent.Valid() || !i.Admission.Valid() || i.Admission.TaskID != i.TaskID ||
		!i.Expected.Complete(task.Codex) || !codex.Identifier(i.Expected.ThreadID) || !codex.Identifier(i.Expected.TurnID) ||
		!task.Text(d.Message, 8192) || strings.TrimSpace(d.Message) == "" || progress == nil {
		return refused("CODEX_TASK_INVALID"), nil
	}
	if !c.sendable(i) {
		return refused("TASK_CONTROL_NOT_QUALIFIED"), nil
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
	c.used[i.OperationID] = fingerprint
	if c.dispatchRecheck == nil {
		c.blocked = true
		return unknown(i.Expected), nil
	}
	// A newly owned continuation must not retain the prior dispatch's sink,
	// including while read-only selection/parent witnesses are in flight.
	c.eventMu.Lock()
	c.events = nil
	c.eventMu.Unlock()
	qualified, err := c.qualify(ctx)
	if err != nil {
		return refused("CODEX_SELECTION_UNAVAILABLE"), nil
	}
	m, err := c.rpc(ctx, "thread/read", map[string]any{
		"threadId":     i.Expected.ThreadID,
		"includeTurns": false,
	})
	if err != nil {
		return refused("CODEX_PARENT_UNAVAILABLE"), nil
	}
	thread, ok := fields.Object(m, "thread")
	if !ok || !fields.Equals(thread, "id", i.Expected.ThreadID) || !fields.Equals(thread, "projectId", i.Binding.ProjectID) ||
		!fields.Equals(thread, "cwd", i.Binding.Writer.Path) || !fields.Equals(thread, "model", i.Binding.Model) {
		return refused("CODEX_PARENT_MISMATCH"), nil
	}
	ended, ok := c.followupTurns(ctx, i.Expected, task.Reference{})
	if !ok {
		// The code keeps its first name: a parent that has not ended is refused.
		return refused("CODEX_COMPLETED_PARENT_REQUIRED"), nil
	}
	if err := c.current(ctx, qualified.epoch); err != nil {
		return refused(codex.SelectionChanged), nil
	}
	// Loading subscribes this connection but starts no turn. Even a lost
	// reply leaves a handed off task with no work sent.
	m, err = c.mutationRPC(ctx, "thread/resume", map[string]any{
		"threadId":       i.Expected.ThreadID,
		"excludeTurns":   true,
		"cwd":            i.Binding.Writer.Path,
		"model":          i.Binding.Model,
		"sandbox":        c.selection.Sandbox,
		"approvalPolicy": c.selection.ApprovalPolicy,
	}, i, qualified)
	if resumed, matches := checkedThread(c.selection, m); err != nil || !matches || resumed != i.Expected.ThreadID {
		return c.unanswered(errNotWritten, i, i.Expected)
	}
	if latest, ok := c.followupTurns(ctx, i.Expected, task.Reference{}); !ok || latest != ended {
		return refused("CODEX_COMPLETED_PARENT_REQUIRED"), nil
	}
	if err := c.current(ctx, qualified.epoch); err != nil {
		return refused(codex.SelectionChanged), nil
	}
	ref := i.Expected
	uncertain := func() (task.Receipt, error) { c.blocked = true; return unknown(ref), nil }
	params := turnParameters(c.selection, i.Expected.ThreadID, d)
	// The vendor method has no parent CAS. Pre/post history witnesses detect a
	// changed parent conservatively; any failure from the first byte is uncertain.
	if prepare != nil {
		prepare(qualified.epoch)
	}
	m, err = c.mutationRPC(ctx, "turn/start", params, i, qualified)
	if err != nil {
		return c.unanswered(err, i, ref)
	}
	turn, ok := fields.Object(m, "turn")
	id, haveID := fields.Text(turn, "id")
	if !ok || !haveID || !codex.Identifier(id) || id == i.Expected.TurnID {
		return uncertain()
	}
	ref.TurnID = id
	if err := publish(progress, ref); err != nil {
		return uncertain()
	}
	if after, ok := c.followupTurns(ctx, i.Expected, ref); !ok || after != ended {
		return uncertain()
	}
	if err := c.current(ctx, qualified.epoch); err != nil {
		return uncertain()
	}
	return task.Receipt{
		State:     task.Known,
		Reference: ref,
		Lifecycle: task.Running,
	}, nil
}

// followupTurns checks the exact descending prefix, not an arbitrary matching
// historical turn. A cursor is allowed: older history does not affect the pair.
// It answers how the parent ended; a running or unrecognized status is none.
func (c *Client) followupTurns(ctx context.Context, parent, started task.Reference) (task.Lifecycle, bool) {
	limit := 1
	if started != (task.Reference{}) {
		limit = 2
	}
	m, err := c.rpc(ctx, "thread/turns/list", map[string]any{
		"threadId":      parent.ThreadID,
		"cursor":        nil,
		"limit":         limit,
		"sortDirection": "desc",
		"itemsView":     "notLoaded",
	})
	if err != nil {
		return task.Unknown, false
	}
	rows, ok := fields.Array(m, "data", limit)
	if !ok || len(rows) != limit {
		return task.Unknown, false
	}
	if _, _, ok := fields.Next(m); !ok {
		return task.Unknown, false
	}
	last, err := fields.Parse(rows[limit-1])
	if err != nil || !fields.Equals(last, "id", parent.TurnID) {
		return task.Unknown, false
	}
	ended, ok := turnLifecycle(last)
	if !ok || !ended.Terminal() {
		return task.Unknown, false
	}
	if limit == 2 {
		first, err := fields.Parse(rows[0])
		if err != nil || !fields.Equals(first, "id", started.TurnID) {
			return task.Unknown, false
		}
		if _, ok := turnLifecycle(first); !ok {
			return task.Unknown, false
		}
	}
	return ended, true
}
