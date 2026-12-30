package root

import (
	"cmp"
	"context"

	computerport "github.com/legrch/farol/apps/engine/modules/computer/app/port"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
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

// PublicationClock prefers the currently supplied clock to the disk clock.
func PublicationClock(clock computerport.Clock) computerport.Clock {
	return cmp.Or(clock, computerport.Clock(accessrepo.Clock{}))
}

// Peer reads both parts of the desktop context from one current identity.
func (held Root) Peer() wire.Context {
	id := held.Identity()
	return Peer(id.ProfileID, id.BackendGeneration)
}
