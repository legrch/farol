// Package conversation is the Chat desktop adapter for the conversation
// feature. It carries the two read-only history reads, which have no
// live-handle registry or execution methods, and the saved conversation of a
// profile (see Saved); live conversation state and turns join it later, so the
// binding and evidence wire mapping lives here. Each action lives in its own
// file; this file only names the history methods.
package conversation

import (
	"context"

	conversationct "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	"github.com/legrch/farol/transport/desktop"
)

// History is the consumer-owned view of the retained conversation history.
// The facade performs current authority and exact ancestor qualification.
type History interface {
	List(context.Context, uint32) (*conversationct.HistoryPage, error)
	Read(context.Context, conversationct.HistoryKey) (*conversationct.Result, error)
}

// Methods exposes the two historical reads. Neither carries an operation
// identity, creates a handle or grants Send, Follow, resume or acknowledgement.
func Methods(history History) map[string]desktop.Method {
	return map[string]desktop.Method{"chat.history.list": list(history), "chat.history.result": result(history)}
}
