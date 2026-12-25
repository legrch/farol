package codex

import (
	"bytes"
	"context"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	task "github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// NewTurn answers with the client.TurnFinder contract. An error never carries
// what the host said.
func (c *Client) NewTurn(parent context.Context, b task.Binding, known task.Reference, messageID string) (string, bool, error) {
	ctx, leave, err := c.enter(parent)
	if err != nil {
		return "", false, task.ErrUnknown
	}
	defer leave()
	// The message witness covers the ID and the order of a turn's items. A known
	// turn is a follow-up's parent, and only the follow-up witness covers the
	// newest-first order that finds what came after it.
	if !task.ID(messageID) || !c.message.valid(c.selection) || b != c.selection.Binding || known.SessionID != "" || known.InvocationID != "" || !providerID(known.ThreadID) ||
		(known.TurnID != "" && (!providerID(known.TurnID) || !c.followup.valid(c.selection))) {
		return "", false, task.ErrUnknown
	}
	if c.verify(ctx) != nil || c.ensure(ctx) != nil {
		return "", false, task.ErrUnknown
	}
	epoch := c.connection.epoch.Load()
	if readThread(ctx, c.rpc, b, known.ThreadID) != nil {
		return "", false, task.ErrUnknown
	}
	id, err := c.onlyTurnAfter(ctx, known)
	if err == nil && id != "" {
		var sent bool
		if sent, err = c.opensWith(ctx, known.ThreadID, id, messageID); !sent {
			id = ""
		}
	}
	// The pages are not atomic with the membership checked before them.
	if err != nil || readThread(ctx, c.rpc, b, known.ThreadID) != nil || c.current(ctx, epoch) != nil {
		return "", false, task.ErrUnknown
	}
	return id, id != "", nil
}

// onlyTurnAfter names the one turn newer than the known one, which the same page
// must reach, or the one turn of a thread that had none. It names none when the
// page holds no such single turn, and errs on a page that cannot be trusted.
func (c *Client) onlyTurnAfter(ctx context.Context, known task.Reference) (string, error) {
	m, err := c.rpc(ctx, "thread/turns/list", map[string]any{"threadId": known.ThreadID, "cursor": nil, "limit": 2, "sortDirection": "desc", "itemsView": "notLoaded"})
	if err != nil {
		return "", task.ErrUnknown
	}
	rows, ok := array(m, "data", 2)
	_, last, paged := next(m)
	if !ok || !paged {
		return "", task.ErrUnknown
	}
	ids, states := make([]string, len(rows)), make([]task.Lifecycle, len(rows))
	for n, raw := range rows {
		row, err := parse(raw)
		if err != nil {
			return "", task.ErrUnknown
		}
		id, named := str(row, "id")
		state, recognized := turnLifecycle(row)
		if !named || !providerID(id) || !recognized || slices.Contains(ids[:n], id) {
			return "", task.ErrUnknown
		}
		ids[n], states[n] = id, state
	}
	// Older turns may follow the known one. A thread that had none has no more.
	if known.TurnID == "" {
		// A page with a cursor and no turn has not read the history.
		if len(ids) == 0 && !last {
			return "", task.ErrUnknown
		}
		if len(ids) == 1 && last {
			return ids[0], nil
		}
		return "", nil
	}
	// The known turn bounds what is newer. A thread that ends without it, or a
	// page that had room for it and holds no such turn, was not read.
	if !slices.Contains(ids, known.TurnID) && (last || len(ids) < 2) {
		return "", task.ErrUnknown
	}
	if len(ids) != 2 || ids[1] != known.TurnID {
		return "", nil
	}
	// Nothing follows a turn that still runs.
	if !states[1].Terminal() {
		return "", task.ErrUnknown
	}
	return ids[0], nil
}

// opensWith reports that the first user message of a turn names the sent one. A
// turn somebody else started has another client ID or none, whatever it says, and
// so does every turn of a Codex that keeps none. A client ID that is no string
// cannot be compared.
func (c *Client) opensWith(ctx context.Context, threadID, turnID, messageID string) (bool, error) {
	m, err := c.rpc(ctx, "thread/items/list", map[string]any{"threadId": threadID, "turnId": turnID, "cursor": nil, "limit": pageSize, "sortDirection": "asc"})
	if err != nil {
		return false, task.ErrUnknown
	}
	rows, ok := array(m, "data", pageSize)
	_, last, paged := next(m)
	if !ok || !paged {
		return false, task.ErrUnknown
	}
	for _, raw := range rows {
		row, err := parse(raw)
		if err != nil {
			return false, task.ErrUnknown
		}
		item, ok := object(row, "item")
		kind, typed := str(item, "type")
		if !equals(row, "turnId", turnID) || !ok || !typed {
			return false, task.ErrUnknown
		}
		if kind == "userMessage" {
			if raw, present := item["clientId"]; !present || bytes.Equal(raw, []byte("null")) {
				return false, nil
			}
			sent, named := str(item, "clientId")
			if !named {
				return false, task.ErrUnknown
			}
			return sent == messageID, nil
		}
	}
	// The first user message may be on a page that was not read.
	if !last {
		return false, task.ErrUnknown
	}
	return false, nil
}

// handedOff reports a task with an admission and no Chat parent.
func handedOff(i task.Intent) bool {
	return i.Parent == (task.Parent{}) && i.Admission != (task.AdmissionBinding{})
}

// sendable refuses a start of a handed off task that could not be known again
// once its reply is lost. Every other start is left alone.
func (c *Client) sendable(i task.Intent) bool {
	return !handedOff(i) || c.message.valid(c.selection)
}

// nameMessage names the message of a start of a handed off task, so that NewTurn
// can tell its turn from any other. What a Chat delegation sends is unchanged.
func nameMessage(params map[string]any, i task.Intent) {
	if handedOff(i) {
		params["clientUserMessageId"] = i.OperationID
	}
}

var _ client.TurnFinder = (*Client)(nil)
