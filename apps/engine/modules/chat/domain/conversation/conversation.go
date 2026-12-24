// Package conversation holds the target of one saved conversation, the metadata
// a finished one retains, and the one conversation address a profile keeps with
// the policy over it.
package conversation

import (
	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

type Mode string

const (
	NewSaved   Mode = "new-saved"
	OwnedSaved Mode = "owned-saved"
)

// Target is selected only by Chat from a live owned conversation. A URL is not
// accepted. OwnedSaved must never create a replacement provider conversation.
type Target struct {
	Required                            selection.RequiredControls
	Mode                                Mode
	ConversationID                      string
	PreviousUserTurnID, PreviousReplyID string
	Selection                           selection.Selection
	Resolution                          selection.ModelResolution
}

func (t Target) Valid() bool {
	if !t.Required.Valid(t.Selection) || !t.Selection.Valid() || !t.Resolution.Valid(t.Selection) {
		return false
	}
	switch t.Mode {
	case NewSaved:
		return t.ConversationID == "" && t.PreviousUserTurnID == "" && t.PreviousReplyID == ""
	case OwnedSaved:
		return opaque.Valid(t.ConversationID) && opaque.Valid(t.PreviousUserTurnID) && opaque.Valid(t.PreviousReplyID)
	}
	return false
}
