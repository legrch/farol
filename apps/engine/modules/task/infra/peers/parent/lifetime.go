// Package parent reads the identity of the Chat owner a handoff is made under.
package parent

import (
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Backend supplies the identity of the Chat owner at handoff time.
type Backend interface {
	Peer() wire.Context
	Owner() string
}

// Origin reads the identity of the Chat owner at handoff time.
func Origin(chat Backend) codex.ProfileOrigin {
	return codex.ProfileOrigin{ProfileID: chat.Peer().ProfileId, BackendGeneration: chat.Peer().BackendGeneration, OwnerID: chat.Owner()}
}
