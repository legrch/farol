// Package conversation holds the target of one saved conversation, the metadata
// a finished one retains, and the one conversation address a profile keeps with
// the policy over it.
package conversation

import (
	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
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

// AccountScope pins the approval to the conversation's original session.
func AccountScope(b turn.TurnBinding) account.Scope {
	return account.Scope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerID: b.OwnerID, SessionID: b.SessionID}
}

// SameOwner compares the task and approval lifetime independently of the tab.
func SameOwner(a, b turn.TurnBinding) bool {
	return AccountScope(a) == AccountScope(b) && a.TaskID == b.TaskID &&
		a.TaskEpoch == b.TaskEpoch && a.ParticipantID == b.ParticipantID
}

// Succeeds compares a turn with an ancestor. Only Follows knows the immediate
// predecessor, so it checks turn ID reuse there.
func Succeeds(previous, next turn.TurnBinding) bool {
	return SameOwner(previous, next) && next.TurnGeneration > previous.TurnGeneration &&
		next.OperationID != previous.OperationID
}

// Follows requires the same account, model mapping and controls on a live turn.
func (i Input) Follows(previous turn.TurnBinding, target Target) bool {
	return Succeeds(previous, i.Binding) && i.Binding.TurnID != previous.TurnID &&
		i.Selection == target.Selection && i.Required == target.Required && i.Resolution == target.Resolution
}

// Resumes checks a retained turn from an earlier backend. The old record has
// no required mask, so observed effort cannot become optional on recovery.
func (i Input) Resumes(previous turn.TurnBinding, requested selection.Selection, observed selection.Facts, evidence selection.Evidence) bool {
	b := i.Binding
	if previous.ProfileID != b.ProfileID || previous.OwnerID != b.OwnerID || previous.BackendGeneration == b.BackendGeneration ||
		previous.OperationID == b.OperationID || previous.TurnID == b.TurnID || i.Selection != requested ||
		evidence.Requested != requested || evidence.Observed != observed || i.Resolution != evidence.Resolution {
		return false
	}
	minimum := selection.RequiredControls{Model: true, Effort: observed.Effort.Known(), Mode: requested.Mode != "", Connector: requested.ToolsEnabled}
	return observed.Matches(requested, minimum) && i.Required.Valid(i.Selection) && (!minimum.Effort || i.Required.Effort)
}

// After targets only the provider conversation and the exact preceding pair.
// Missing anchors make the target invalid, never a request to start over.
func (i Input) After(conversationID, userTurnID, replyID string) Target {
	return Target{
		Mode: OwnedSaved, ConversationID: conversationID, PreviousUserTurnID: userTurnID, PreviousReplyID: replyID,
		Required: i.Required, Selection: i.Selection, Resolution: i.Resolution,
	}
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
