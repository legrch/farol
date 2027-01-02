package codex

import (
	"context"
	"slices"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
	"github.com/legrch/farol/pkg/fields"
)

// FindNewTurn answers with the client.TurnFinder contract. An error never carries
// what the host said.
func (c *Client) FindNewTurn(parent context.Context, input clientport.FindNewTurnParams) (*string, error) {
	b, known, messageID := input.Binding, input.Known, input.MessageID

	ctx, leave, err := c.enter(parent)
	if err != nil {
		return nil, domain.ErrUnknown
	}
	defer leave()
	// No message witness is asked for: it is held in memory, and only a start that
	// had it was sent with an ID. That the one newer turn names this ID is the
	// proof itself, and a Codex that keeps none shows no such turn. A known turn
	// is a follow-up's parent, and only the follow-up witness covers the
	// newest-first order that finds what came after it.
	if !task.ID(messageID) || b != c.selection.Binding || known.SessionID != "" || known.InvocationID != "" || !codex.Identifier(known.ThreadID) ||
		(known.TurnID != "" && (!codex.Identifier(known.TurnID) || !selectionclient.ValidFollowup(c.followup, c.selection))) {
		return nil, domain.ErrUnknown
	}
	if c.verify(ctx) != nil || c.ensure(ctx) != nil {
		return nil, domain.ErrUnknown
	}
	epoch := c.connection.epoch.Load()
	if readThread(ctx, c.rpc, b, known.ThreadID) != nil {
		return nil, domain.ErrUnknown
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
		return nil, domain.ErrUnknown
	}
	if id != "" {
		return &id, nil
	}
	return nil, nil
}

// onlyTurnAfter names the one turn newer than the known one, which the same page
// must reach, or the one turn of a thread that had none. It names none when the
// page holds no such single turn, and errs on a page that cannot be trusted.
func (c *Client) onlyTurnAfter(ctx context.Context, known task.Reference) (string, error) {
	m, err := c.rpc(ctx, "thread/turns/list", map[string]any{
		"threadId":      known.ThreadID,
		"cursor":        nil,
		"limit":         2,
		"sortDirection": "desc",
		"itemsView":     "notLoaded",
	})
	if err != nil {
		return "", domain.ErrUnknown
	}
	rows, ok := fields.Array(m, "data", 2)
	_, last, paged := fields.Next(m)
	if !ok || !paged {
		return "", domain.ErrUnknown
	}
	ids, states := make([]string, len(rows)), make([]task.Lifecycle, len(rows))
	for n, raw := range rows {
		row, err := fields.Parse(raw)
		if err != nil {
			return "", domain.ErrUnknown
		}
		id, named := fields.Text(row, "id")
		state, recognized := turnLifecycle(row)
		if !named || !codex.Identifier(id) || !recognized || slices.Contains(ids[:n], id) {
			return "", domain.ErrUnknown
		}
		ids[n], states[n] = id, state
	}
	// Older turns may follow the known one. A thread that had none has no more.
	if known.TurnID == "" {
		// A page with a cursor and no turn has not read the history.
		if len(ids) == 0 && !last {
			return "", domain.ErrUnknown
		}
		if len(ids) == 1 && last {
			return ids[0], nil
		}
		return "", nil
	}
	// The known turn bounds what is newer. A thread that ends without it, or a
	// page that had room for it and holds no such turn, was not read.
	if !slices.Contains(ids, known.TurnID) && (last || len(ids) < 2) {
		return "", domain.ErrUnknown
	}
	if len(ids) != 2 || ids[1] != known.TurnID {
		return "", nil
	}
	// Nothing follows a turn that still runs.
	if !states[1].Terminal() {
		return "", domain.ErrUnknown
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
		return false, domain.ErrUnknown
	}
	return sent, nil
}
