package port

import (
	"context"

	"github.com/legrch/farol/modules/chat/domain/browser"
	"github.com/legrch/farol/modules/chat/domain/selection"
	"github.com/legrch/farol/modules/chat/domain/turn"
)

type VerifiedBrowser interface {
	Browser
	VerifySend(browser.VerifySendRequest) (*browser.SendVerification, error)
}

// IntentDigester returns lowercase SHA-256 of the complete canonical input.
// App prepares the bytes; concrete hashing stays injected. Hashing performs no
// provider/native IO. A digest includes identity, target, selection and prompt.
type IntentDigester interface{ Digest([]byte) (string, error) }

type ConversationInput struct {
	Required   selection.RequiredControls
	Binding    turn.TurnBinding
	Selection  selection.Selection
	Resolution selection.ModelResolution
	Prompt     string
}

// Output events and retained content are explicit authorized consumer data,
// never Activity/default progress or journal fields. No usage/reasoning/token
// fields exist. Frames are observed/replayed through this SAME Chat executor.
type ConversationResult struct {
	Binding                                                               turn.TurnBinding
	ProviderConversationID, ProviderUserTurnID, ProviderReplyID, ResultID string
	Requested                                                             selection.Selection
	Observed                                                              selection.Facts
	Text                                                                  string
	Phase, Outcome, Code                                                  string
	Evidence                                                              selection.Evidence
	Complete, Acknowledged                                                bool
}
type ConversationState struct {
	Binding                turn.TurnBinding
	ProviderConversationID string
	Requested              selection.Selection
	Evidence               selection.Evidence
	Prepared               bool
	Phase                  string
	HasResult              bool
	DeliveryAcknowledged   bool
	LifecycleSettled       bool
	Released               bool
	// FollowReady observes the latest completed, acknowledged, settled and
	// released turn. It grants no admission or future Send authority.
	FollowReady bool
}

type ConversationOwner interface {
	WithConversation(context.Context, func(ConversationState) error) error
}
