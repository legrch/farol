package peer

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// ComputerContext is a content-free observation of one actual admitted owner.
// Values correlate a relay callback; they cannot create admission or a grant.
type ComputerContext struct {
	Binding             turn.TurnBinding
	Browser             browser.Binding
	UserTurnID, ReplyID string
	SourceSequence      uint64
}

// ComputerReturn is supplied by trusted composition after the existing host
// caller-relay returned the exact result. It does not prove provider consumption.
// No tool arguments, result bytes or history payload are stored by Chat.
type ComputerReturn struct {
	Context  ComputerContext
	CallID   string
	Returned bool
}
