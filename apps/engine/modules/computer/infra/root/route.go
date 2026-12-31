package root

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// SessionStatus reads the current store at call time.
func (held Root) SessionStatus(ctx context.Context) (uint64, bool, error) {
	status, err := held.Store().Status(ctx)
	return status.Generation, status.ApprovalPresent, err
}

// Peer projects only the public desktop context from a publication identity.
func Peer(profileID, generation string) wire.Context {
	return wire.Context{ProfileId: profileID, BackendGeneration: generation}
}

// Peer reads both parts of the desktop context from one current identity.
func (held Root) Peer() wire.Context {
	id := held.Identity()
	return Peer(id.ProfileID, id.BackendGeneration)
}
