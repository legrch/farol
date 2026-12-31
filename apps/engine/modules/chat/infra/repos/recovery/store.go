package recovery

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
)

// Stores opens the original child handoff store for terminal recording.
type Stores struct{}

var _ repo.RecoveryStores = Stores{}

// Handoffs opens the handoff journal for a terminal record.
func (Stores) Handoffs(ctx context.Context, p recovery.RecoveryProfile, chat recovery.RecoveryRoot) (repo.RecoveryHandoffStore, error) {
	handoffRepo, err := handoff.New(ctx, handoffRoots(p, chat))
	if err != nil {
		return nil, err
	}
	return handoffRepo, nil
}

// handoffRoots binds the selected parent and the Chat root of a handoff store.
func handoffRoots(p recovery.RecoveryProfile, chat recovery.RecoveryRoot) handoff.Roots {
	return handoff.Roots{
		ProfileID: p.ProfileID,
		Parent:    handoff.Root{Path: p.Root, Identity: journal.Root{Device: p.Device, Inode: p.Inode, OwnerUID: chat.OwnerUID}},
		Chat:      handoff.Root{Path: chat.Path, Identity: journal.Root{Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}},
	}
}
