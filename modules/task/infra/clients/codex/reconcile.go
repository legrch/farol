package codex

import (
	"context"

	"github.com/legrch/farol/modules/task/app/ports/client"
	task "github.com/legrch/farol/modules/task/domain/task"
)

// NewTurn never answers client.NoNewTurn: a server that accepted a start may run
// it at any later time, and nothing it lets us read bounds that.
func (c *Client) NewTurn(parent context.Context, b task.Binding, known task.Reference, messageID string) client.NewTurn {
	cannotTell := client.NewTurn{Answer: client.NewTurnUnknown}
	ctx, leave, err := c.enter(parent)
	if err != nil {
		return cannotTell
	}
	defer leave()
	// A known turn is a follow-up's parent, and only the follow-up witness covers
	// the newest-first order that finds what came after it.
	if !task.ID(messageID) || b != c.selection.Binding || known.SessionID != "" || known.InvocationID != "" || !providerID(known.ThreadID) ||
		(known.TurnID != "" && (!providerID(known.TurnID) || !c.followup.valid(c.selection))) {
		return cannotTell
	}
	if c.verify(ctx) != nil || c.ensure(ctx) != nil {
		return cannotTell
	}
	epoch := c.connection.epoch.Load()
	if readThread(ctx, c.rpc, b, known.ThreadID) != nil {
		return cannotTell
	}
	id, ok := c.onlyTurnAfter(ctx, known)
	if !ok || !c.opensWith(ctx, known.ThreadID, id, messageID) {
		return cannotTell
	}
	// The pages are not atomic with the membership checked before them.
	if readThread(ctx, c.rpc, b, known.ThreadID) != nil || c.current(ctx, epoch) != nil {
		return cannotTell
	}
	return client.NewTurn{Answer: client.OneNewTurn, TurnID: id}
}

// onlyTurnAfter names the one turn newer than the known one, which the same page
// must reach, or the one turn of a thread that had none.
func (c *Client) onlyTurnAfter(ctx context.Context, known task.Reference) (string, bool) {
	m, err := c.rpc(ctx, "thread/turns/list", map[string]any{"threadId": known.ThreadID, "cursor": nil, "limit": 2, "sortDirection": "desc", "itemsView": "notLoaded"})
	if err != nil {
		return "", false
	}
	rows, ok := array(m, "data", 2)
	_, last, paged := next(m)
	want := 2
	if known.TurnID == "" {
		want = 1
	}
	// Older turns may follow the known one. A thread that had none has no more.
	if !ok || !paged || len(rows) != want || (known.TurnID == "" && !last) {
		return "", false
	}
	first, err := parse(rows[0])
	if err != nil {
		return "", false
	}
	id, ok := str(first, "id")
	if _, recognized := turnLifecycle(first); !ok || !recognized || !providerID(id) || id == known.TurnID {
		return "", false
	}
	if known.TurnID != "" {
		before, err := parse(rows[1])
		if err != nil || !equals(before, "id", known.TurnID) {
			return "", false
		}
		if ended, ok := turnLifecycle(before); !ok || !ended.Terminal() {
			return "", false
		}
	}
	return id, true
}

// opensWith reports that the first user message of a turn names the sent one. A
// turn somebody else started has another client ID or none, whatever it says, and
// so does every turn of a Codex that keeps none.
func (c *Client) opensWith(ctx context.Context, threadID, turnID, messageID string) bool {
	m, err := c.rpc(ctx, "thread/items/list", map[string]any{"threadId": threadID, "turnId": turnID, "cursor": nil, "limit": pageSize, "sortDirection": "asc"})
	if err != nil {
		return false
	}
	rows, ok := array(m, "data", pageSize)
	if !ok {
		return false
	}
	for _, raw := range rows {
		row, err := parse(raw)
		if err != nil {
			return false
		}
		item, ok := object(row, "item")
		kind, typed := str(item, "type")
		if !equals(row, "turnId", turnID) || !ok || !typed {
			return false
		}
		if kind == "userMessage" {
			return equals(item, "clientId", messageID)
		}
	}
	return false
}

// nameMessage names the message of a start of a handed off task, one with an
// admission and no Chat parent, so that NewTurn can tell its turn from any other.
// What a Chat delegation sends is unchanged.
func nameMessage(params map[string]any, i task.Intent) {
	if i.Parent == (task.Parent{}) && i.Admission != (task.AdmissionBinding{}) {
		params["clientUserMessageId"] = i.OperationID
	}
}

var _ client.TurnFinder = (*Client)(nil)
