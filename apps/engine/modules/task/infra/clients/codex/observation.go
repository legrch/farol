package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	catalogueclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/catalogue"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
	"github.com/legrch/farol/pkg/fields"
)

// observe keeps one look inside the original Client gate/budget and holds it to
// the connection it began on. The final text of a completed turn is read only
// where final asks for it.
func (c *Client) observe(parent context.Context, b task.Binding, ref task.Reference, final bool) (clientport.Observation, error) {
	ctx, leave, err := c.enter(parent)
	if err != nil {
		return clientport.Observation{}, domain.ErrUnknown
	}
	defer leave()
	if b != c.selection.Binding || !ref.Complete(task.Codex) || !codex.Identifier(ref.ThreadID) || !codex.Identifier(ref.TurnID) {
		return clientport.Observation{}, domain.ErrIdentity
	}
	if err := c.verify(ctx); err != nil {
		return clientport.Observation{}, domain.ErrUnknown
	}
	if err := c.ensure(ctx); err != nil {
		return clientport.Observation{}, domain.ErrUnknown
	}
	epoch := c.connection.epoch.Load()
	read := c.rpc
	if err := c.member(ctx, read, b, ref.ThreadID); err != nil {
		return clientport.Observation{}, domain.ErrUnknown
	}
	lifecycle, err := readTurn(ctx, read, ref)
	if err != nil {
		return clientport.Observation{}, domain.ErrUnknown
	}
	text, unreadable := "", false
	if lifecycle == task.Completed && final {
		// Few items at a time only for a handed off task, which only a publication
		// with the message proof has: what reads a delegated turn asks for as many
		// calls as ever.
		limit, pages := catalogueclient.PageSize, catalogueclient.MaxPages
		if selectionclient.ValidMessage(c.message, c.selection) {
			limit, pages = evidencePageLimit, evidencePageCount
		}
		text, err = readFinal(ctx, read, ref, limit, pages)
		switch {
		case errors.Is(err, errFinalUnreadable):
			unreadable = true
		case err != nil && c.connection.oversized.Load():
			// One page too large for the transport ended the connection, so the
			// thread cannot be asked again. Nothing of the page is told, and the
			// turn's end was read under the check above.
			if c.verify(ctx) != nil || c.connection.epoch.Load() != epoch {
				return clientport.Observation{}, domain.ErrUnknown
			}
			return clientport.Observation{
				Reference:  ref,
				Lifecycle:  lifecycle,
				Unreadable: true,
			}, nil
		case err != nil:
			return clientport.Observation{}, domain.ErrUnknown
		}
	}
	// History is a non-atomic read. Check exact membership again after awaited
	// turn/item pages; a changed project/writer/model cannot disclose the result.
	if err := c.member(ctx, read, b, ref.ThreadID); err != nil {
		return clientport.Observation{}, domain.ErrUnknown
	}
	if err := c.current(ctx, epoch); err != nil {
		return clientport.Observation{}, domain.ErrUnknown
	}
	return clientport.Observation{
		Reference:  ref,
		Lifecycle:  lifecycle,
		Result:     text,
		Unreadable: unreadable,
	}, nil
}

type historyRead func(context.Context, string, any) (map[string]json.RawMessage, error)

// member proves the thread of a task. Under a selection that only stops that is the
// very thread and no more: its folder, model and project may have changed since.
func (c *Client) member(ctx context.Context, read historyRead, b task.Binding, id string) error {
	if c.selection.StopOnly {
		_, err := namedThread(ctx, read, id)
		return err
	}
	return readThread(ctx, read, b, id)
}

// namedThread is what Codex answers of the thread with exactly this ID.
func namedThread(ctx context.Context, read historyRead, id string) (map[string]json.RawMessage, error) {
	m, err := read(ctx, "thread/read", map[string]any{
		"threadId":     id,
		"includeTurns": false,
	})
	if err != nil {
		return nil, err
	}
	thread, ok := fields.Object(m, "thread")
	if !ok || !fields.Equals(thread, "id", id) {
		return nil, domain.ErrUnknown
	}
	return thread, nil
}

func readThread(ctx context.Context, read historyRead, b task.Binding, id string) error {
	thread, err := namedThread(ctx, read, id)
	if err != nil {
		return err
	}
	if !fields.Equals(thread, "projectId", b.ProjectID) || !fields.Equals(thread, "cwd", b.Writer.Path) || !fields.Equals(thread, "model", b.Model) {
		return domain.ErrUnknown
	}
	return nil
}

func readTurn(ctx context.Context, read historyRead, ref task.Reference) (task.Lifecycle, error) {
	var cursor any
	seen := map[string]bool{}
	ids := map[string]bool{}
	lifecycle := task.Unknown
	matches := 0
	for page := 0; page < catalogueclient.MaxPages; page++ {
		m, err := read(ctx, "thread/turns/list", map[string]any{
			"threadId":  ref.ThreadID,
			"cursor":    cursor,
			"limit":     catalogueclient.PageSize,
			"itemsView": "notLoaded",
		})
		if err != nil {
			return task.Unknown, err
		}
		rows, ok := fields.Array(m, "data", catalogueclient.PageSize)
		if !ok {
			return task.Unknown, domain.ErrProxyProtocol
		}
		for _, raw := range rows {
			r, err := fields.Parse(raw)
			if err != nil {
				return task.Unknown, domain.ErrProxyProtocol
			}
			id, ok := fields.Text(r, "id")
			if !ok || !codex.Identifier(id) || ids[id] {
				return task.Unknown, domain.ErrProxyProtocol
			}
			ids[id] = true
			if id == ref.TurnID {
				lifecycle, ok = turnLifecycle(r)
				if !ok {
					return task.Unknown, domain.ErrProxyProtocol
				}
				matches++
			}
		}
		n, done, ok := fields.Next(m)
		if !ok {
			return task.Unknown, domain.ErrProxyProtocol
		}
		if done {
			if matches == 1 {
				return lifecycle, nil
			}
			return task.Unknown, domain.ErrUnknown
		}
		if seen[n] {
			return task.Unknown, domain.ErrProxyProtocol
		}
		seen[n] = true
		cursor = n
	}
	return task.Unknown, domain.ErrProxyProtocol
}

// errFinalUnreadable says that the items of a completed turn give no one final
// answer within the client's bounds. It never leaves the client, so it has no
// code of its own.
var errFinalUnreadable = fmt.Errorf("%w", domain.ErrProxyProtocol)

// pagingWindow is the shortest call that reserves time for final checks.
const pagingWindow = callBudget / 4

// paging says when the pages of one look have to stop, so that there is still
// time to check what was read. A look with less than the window pages on until
// its time is over, and is then unknown.
func paging(ctx context.Context) (spent func() bool) {
	deadline, bounded := ctx.Deadline()
	window := time.Until(deadline)
	if !bounded || window < pagingWindow {
		return func() bool { return false }
	}
	reserve := window / 4
	return func() bool { return time.Until(deadline) < reserve }
}

// readFinal reads the items of a turn, limit at a time over pages at most.
func readFinal(ctx context.Context, read historyRead, ref task.Reference, limit, pages int) (string, error) {
	var cursor any
	seen := map[string]bool{}
	ids := map[string]bool{}
	matches := 0
	text := ""
	spent := paging(ctx)
	for page := 0; page < pages; page++ {
		if page > 0 && spent() {
			// A later observation may have time to reach the final page.
			return "", domain.ErrUnknown
		}
		m, err := read(ctx, "thread/items/list", map[string]any{
			"threadId": ref.ThreadID,
			"turnId":   ref.TurnID,
			"cursor":   cursor,
			"limit":    limit,
		})
		if err != nil {
			return "", err
		}
		rows, ok := fields.Array(m, "data", limit)
		if !ok {
			return "", domain.ErrProxyProtocol
		}
		for _, raw := range rows {
			r, err := fields.Parse(raw)
			if err != nil {
				return "", domain.ErrProxyProtocol
			}
			item, ok := fields.Object(r, "item")
			id, haveID := fields.Text(item, "id")
			if !fields.Equals(r, "turnId", ref.TurnID) || !ok || !haveID || !codex.Identifier(id) || ids[id] {
				return "", domain.ErrProxyProtocol
			}
			ids[id] = true
			// A saved output left out of an entry is not all of what was said.
			if fields.Equals(item, "type", "agentMessage") && bytes.Equal(r["outputDeferred"], []byte("true")) {
				return "", errFinalUnreadable
			}
			if fields.Equals(item, "type", "agentMessage") && fields.Equals(item, "phase", "final_answer") {
				s, ok := fields.Text(item, "text")
				if !ok {
					return "", domain.ErrProxyProtocol
				}
				if !task.Text(s, maxResultBytes) {
					return "", errFinalUnreadable
				}
				matches++
				text = s
			}
		}
		n, done, ok := fields.Next(m)
		if !ok {
			return "", domain.ErrProxyProtocol
		}
		if done {
			if matches == 1 {
				return text, nil
			}
			return "", errFinalUnreadable
		}
		if seen[n] {
			return "", domain.ErrProxyProtocol
		}
		seen[n] = true
		cursor = n
	}
	return "", errFinalUnreadable
}
