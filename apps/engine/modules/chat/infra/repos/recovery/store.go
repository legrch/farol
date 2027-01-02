package recovery

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
)

// Stores opens the original child handoff store for terminal recording.
type Stores struct{}

var _ repoport.RecoveryStores = Stores{}

// OpenHandoffs opens the handoff journal for a terminal record.
func (Stores) OpenHandoffs(ctx context.Context, in repoport.OpenHandoffsParams) (repoport.RecoveryHandoffStore, error) {
	handoffRepo, err := handoffrepo.New(ctx, handoffRoots(in.Profile, in.Chat))
	if err != nil {
		return nil, err
	}
	return handoffRepo, nil
}

// handoffRoots binds the selected parent and the Chat root of a handoff store.
func handoffRoots(p recovery.RecoveryProfile, chat recovery.RecoveryRoot) handoffrepo.Roots {
	return handoffrepo.Roots{
		ProfileID: p.ProfileID,
		Parent: handoffrepo.Root{
			Path: p.Root,
			Identity: journal.Root{
				Device:   p.Device,
				Inode:    p.Inode,
				OwnerUID: chat.OwnerUID,
			},
		},
		Chat: handoffrepo.Root{
			Path: chat.Path,
			Identity: journal.Root{
				Device:   chat.Device,
				Inode:    chat.Inode,
				OwnerUID: chat.OwnerUID,
			},
		},
	}
}
