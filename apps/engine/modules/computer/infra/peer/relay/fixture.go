package relay

import (
	"github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
)

// CallOf is a test seam for the composition tests that acknowledge a call with
// a changed or missing return. Production code never calls it.
func CallOf(value peer.RelayCall) *conversation.ComputerCall {
	selected, ok := value.(*call)
	if !ok {
		return nil
	}
	actual, _ := selected.actual.(*conversation.ComputerCall)
	return actual
}
