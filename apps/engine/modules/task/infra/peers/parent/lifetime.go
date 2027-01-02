// Package parent reads the identity of the Chat owner a handoff is made under.
package parent

import (
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	childrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/child"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Backend supplies the identity of the Chat owner at handoff time.
type Backend interface {
	Peer() wire.Context
	Owner() string
}

// Origin reads the identity of the Chat owner at handoff time.
func Origin(chat Backend) codex.ProfileOrigin {
	return codex.ProfileOrigin{
		ProfileID:         chat.Peer().ProfileId,
		BackendGeneration: chat.Peer().BackendGeneration,
		OwnerID:           chat.Owner(),
	}
}

// Bound reports that this desktop peer, owner and Chat registry still name one
// backend. shape and id are the envelope's checks of a wire value and of an ID,
// which infrastructure may not import.
func Bound(peer wire.Context, owner string, chat Backend, shape func(string, any) error, id func(string) bool) bool {
	return shape("Context", peer) == nil && id(owner) && !childrepo.Missing(chat) && chat.Peer() == peer && chat.Owner() == owner
}
