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
	// No message witness is asked for: it is held in memory, and only a start that
	// had it was sent with an ID. That the one newer turn names this ID is the
	// proof itself, and a Codex that keeps none shows no such turn. A known turn
	// is a follow-up's parent, and only the follow-up witness covers the
	// newest-first order that finds what came after it.
	if !task.ID(messageID) || b != c.selection.Binding || known.SessionID != "" || known.InvocationID != "" || !providerID(known.ThreadID) ||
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
// so does every turn of a Codex that keeps none.
func (c *Client) opensWith(ctx context.Context, threadID, turnID, messageID string) (bool, error) {
	sent := false
	opened, ended, err := c.userMessages(ctx, threadID, turnID, func(id string) bool {
		sent = id == messageID
		return true
	})
	// The first user message may be beyond what was read.
	if err != nil || !opened && !ended {
		return false, task.ErrUnknown
	}
	return sent, nil
}

// Steered answers with the client.TurnFinder contract. An error never carries
// what the host said.
func (c *Client) Steered(parent context.Context, b task.Binding, at task.Reference, messageID string) (bool, error) {
	ctx, leave, err := c.enter(parent)
	if err != nil {
		return false, task.ErrUnknown
	}
	defer leave()
	// Without the witness a message goes out with no ID, so none comes back. Of a
	// Codex that was not asked, that is not known.
	if !c.message.valid(c.selection) {
		if c.measured {
			return false, task.ErrUnsupported
		}
		return false, task.ErrUnknown
	}
	if !task.ID(messageID) || b != c.selection.Binding || !at.Complete(task.Codex) || !providerID(at.ThreadID) || !providerID(at.TurnID) {
		return false, task.ErrUnknown
	}
	if c.verify(ctx) != nil || c.ensure(ctx) != nil {
		return false, task.ErrUnknown
	}
	epoch := c.connection.epoch.Load()
	if readThread(ctx, c.rpc, b, at.ThreadID) != nil {
		return false, task.ErrUnknown
	}
	found, err := c.namedIn(ctx, at, messageID)
	// One page too large for the transport ended the connection, so the turn is
	// read no further, by no later look either. As in Observe, that is a bound.
	if err != nil && c.connection.oversized.Load() {
		if c.verify(ctx) != nil || c.connection.epoch.Load() != epoch {
			return false, task.ErrUnknown
		}
		return false, nil
	}
	// The pages are not atomic with the membership checked before them.
	if err != nil || readThread(ctx, c.rpc, b, at.ThreadID) != nil || c.current(ctx, epoch) != nil {
		return false, task.ErrUnknown
	}
	return found, nil
}

// namedIn reads a turn's items to their end, or until a user message names the
// sent one. A longer turn is read to the client's bound and counts as not naming
// it: no later look reads further, and the task would keep its folder for good.
func (c *Client) namedIn(ctx context.Context, at task.Reference, messageID string) (bool, error) {
	found, _, err := c.userMessages(ctx, at.ThreadID, at.TurnID, func(id string) bool { return id == messageID })
	return found, err
}

// userMessages reads a turn's items oldest first, few at a time as Evidence does,
// and hands the client ID of each user message to stop, until that says so. A
// message without an ID hands over the empty one. An ID that is no string cannot
// be compared. ended says that no item was left unread: the pages are bounded in
// number and by the time of the look.
func (c *Client) userMessages(ctx context.Context, threadID, turnID string, stop func(string) bool) (stopped, ended bool, err error) {
	var cursor any
	cursors := map[string]bool{}
	spent := paging(ctx)
	for page := 0; page < evidencePageCount && (page == 0 || !spent()); page++ {
		m, err := c.rpc(ctx, "thread/items/list", map[string]any{"threadId": threadID, "turnId": turnID, "cursor": cursor, "limit": evidencePageLimit, "sortDirection": "asc"})
		if err != nil {
			return false, false, task.ErrUnknown
		}
		rows, ok := array(m, "data", evidencePageLimit)
		nextCursor, last, paged := next(m)
		if !ok || !paged {
			return false, false, task.ErrUnknown
		}
		for _, raw := range rows {
			row, err := parse(raw)
			if err != nil {
				return false, false, task.ErrUnknown
			}
			item, ok := object(row, "item")
			kind, typed := str(item, "type")
			if !equals(row, "turnId", turnID) || !ok || !typed {
				return false, false, task.ErrUnknown
			}
			if kind != "userMessage" {
				continue
			}
			sent := ""
			if raw, present := item["clientId"]; present && !bytes.Equal(raw, []byte("null")) {
				named := false
				if sent, named = str(item, "clientId"); !named {
					return false, false, task.ErrUnknown
				}
			}
			if stop(sent) {
				return true, last, nil
			}
		}
		if last {
			return false, true, nil
		}
		if cursors[nextCursor] {
			return false, false, task.ErrUnknown
		}
		cursors[nextCursor] = true
		cursor = nextCursor
	}
	return false, false, nil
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
