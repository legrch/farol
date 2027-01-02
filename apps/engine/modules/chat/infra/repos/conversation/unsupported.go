//go:build !darwin && !linux

package conversation

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// Other systems have no private record directory, so nothing is saved there.
type system struct{}

func native() system {
	return system{}
}

// Load reads nothing on this system and says so, rather than finding none.
func (*Repository) Load(context.Context) (*conversation.Record, error) {
	return nil, repoport.ErrSavedConversationUnsafe
}

// Save writes nothing on this system.
func (*Repository) Save(context.Context, conversation.Record) repoport.SavedConversationWrite {
	return repoport.SavedConversationRefused
}

// SetAside moves nothing on this system.
func (*Repository) SetAside(context.Context) repoport.SavedConversationWrite {
	return repoport.SavedConversationRefused
}

// Untold finds nothing set aside on this system.
func (*Repository) Untold(context.Context) (bool, error) {
	return false, nil
}

// Told renames nothing on this system.
func (*Repository) Told(context.Context) repoport.SavedConversationWrite {
	return repoport.SavedConversationRefused
}

// Clear removes nothing on this system.
func (*Repository) Clear(context.Context) repoport.SavedConversationWrite {
	return repoport.SavedConversationRefused
}
