// Package conversation holds the target of one saved conversation, the metadata
// a finished one retains, and the one conversation address a profile keeps with
// the policy over it.
package conversation

import (
	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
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

// Input is what one turn of a live conversation is admitted with.
type Input struct {
	Required   selection.RequiredControls
	Binding    turn.TurnBinding
	Selection  selection.Selection
	Resolution selection.ModelResolution
	Prompt     string
}

// Result is the result of an ended turn. Output events and retained content are
// explicit authorized consumer data, never Activity/default progress or journal
// fields. No usage/reasoning/token fields exist. Frames are observed/replayed
// through this SAME Chat executor.
type Result struct {
	Binding                                                               turn.TurnBinding
	ProviderConversationID, ProviderUserTurnID, ProviderReplyID, ResultID string
	Requested                                                             selection.Selection
	Observed                                                              selection.Facts
	Text                                                                  string
	Phase, Outcome, Code                                                  string
	Evidence                                                              selection.Evidence
	Complete, Acknowledged                                                bool
}

// State is what the owner of a live conversation shows of its current turn.
type State struct {
	Binding                turn.TurnBinding
	ProviderConversationID string
	Requested              selection.Selection
	Evidence               selection.Evidence
	Prepared               bool
	Phase                  string
	HasResult              bool
	// Unsent: the turn ended without its message.
	Unsent               bool
	DeliveryAcknowledged bool
	LifecycleSettled     bool
	Released             bool
	// FollowReady observes the latest completed, acknowledged, settled and
	// released turn. It grants no admission or future Send authority.
	FollowReady bool
}
