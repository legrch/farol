package conversation

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// RemoveCommand is the owner's reset.
type RemoveCommand struct{}

// RemoveResult is the conversation after the record is gone.
type RemoveResult struct {
	client.Known
	// Dismissed names the shared operation this removal gave up, or none.
	Dismissed string
}

// Remove forgets the conversation. The delivery of an unsettled shared
// operation is given up first, so that the next start does not take it up again.
// A profile that knows nothing of its record touches neither file. It is refused,
// and the view stands, only where neither file changed; any other removal that
// is not proven leaves the profile knowing nothing.
func (s *Service) Remove(ctx context.Context, _ RemoveCommand) (*RemoveResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if !s.saved.Available {
		return nil, ErrUnavailable
	}
	dismissed, err := s.parts.Shared.Dismiss(ctx)
	if err != nil {
		s.parts.Log.Println("saved conversation: the shared operation was not dismissed:", err)
		if failure.Of(err) == failure.Unknown {
			s.saved = conversation.Saved{}
			return nil, ErrUnconfirmed
		}
		return nil, ErrUnavailable
	}
	switch s.parts.Records.Clear(ctx) {
	case repo.SavedConversationWritten:
		s.saved = conversation.Saved{Available: true}
		return &RemoveResult{Known: s.known(), Dismissed: dismissed}, nil
	case repo.SavedConversationRefused:
		if dismissed == "" {
			return nil, ErrUnavailable
		}
	}
	s.saved = conversation.Saved{}
	return nil, ErrUnconfirmed
}
