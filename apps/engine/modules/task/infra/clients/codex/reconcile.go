package codex

import (
	"bytes"
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
	"github.com/legrch/farol/pkg/fields"
)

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
		m, err := c.rpc(ctx, "thread/items/list", map[string]any{
			"threadId":      threadID,
			"turnId":        turnID,
			"cursor":        cursor,
			"limit":         evidencePageLimit,
			"sortDirection": "asc",
		})
		if err != nil {
			return false, false, domain.ErrUnknown
		}
		rows, ok := fields.Array(m, "data", evidencePageLimit)
		nextCursor, last, paged := fields.Next(m)
		if !ok || !paged {
			return false, false, domain.ErrUnknown
		}
		for _, raw := range rows {
			row, err := fields.Parse(raw)
			if err != nil {
				return false, false, domain.ErrUnknown
			}
			item, ok := fields.Object(row, "item")
			kind, typed := fields.Text(item, "type")
			if !fields.Equals(row, "turnId", turnID) || !ok || !typed {
				return false, false, domain.ErrUnknown
			}
			if kind != "userMessage" {
				continue
			}
			sent := ""
			if raw, present := item["clientId"]; present && !bytes.Equal(raw, []byte("null")) {
				named := false
				if sent, named = fields.Text(item, "clientId"); !named {
					return false, false, domain.ErrUnknown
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
			return false, false, domain.ErrUnknown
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
	return !handedOff(i) || selectionclient.ValidMessage(c.message, c.selection)
}

// nameMessage names the message of a start of a handed off task, so that FindNewTurn
// can tell its turn from any other. What a Chat delegation sends is unchanged.
func nameMessage(params map[string]any, i task.Intent) {
	if handedOff(i) {
		params["clientUserMessageId"] = i.OperationID
	}
}
