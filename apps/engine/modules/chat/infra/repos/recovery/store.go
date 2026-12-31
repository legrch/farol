package recovery

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
)

// Stores opens the original child handoff store for terminal recording.
type Stores struct{}

var _ repo.RecoveryStores = Stores{}

// Handoffs opens the handoff journal for a terminal record.
func (Stores) Handoffs(ctx context.Context, p recovery.RecoveryProfile, chat recovery.RecoveryRoot) (repo.RecoveryHandoffStore, error) {
	handoffRepo, err := handoffrepo.New(ctx, handoffRoots(p, chat))
	if err != nil {
		return nil, err
	}
	return handoffRepo, nil
}

// handoffRoots binds the selected parent and the Chat root of a handoff store.
func handoffRoots(p recovery.RecoveryProfile, chat recovery.RecoveryRoot) handoffrepo.Roots {
	return handoffrepo.Roots{
		ProfileID: p.ProfileID,
		Parent:    handoffrepo.Root{Path: p.Root, Identity: journal.Root{Device: p.Device, Inode: p.Inode, OwnerUID: chat.OwnerUID}},
		Chat:      handoffrepo.Root{Path: chat.Path, Identity: journal.Root{Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}},
	}
}
