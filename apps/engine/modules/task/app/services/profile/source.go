package profile

import (
	"context"

	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Source is one turn's authority over a current selection. Each Task turn
// retains its own actual parent; only the immutable selection authority is
// shared across follow-up, so the original client's grant callback never needs
// rebinding. Parent IDs remain external lineage values.
type Source struct {
	selection clientport.ProfileAuthority
	profile   *Service
	original  task.Parent
	chat      peerport.ProfileChatBinding
	parent    peerport.ProfileParent
}

func (a *Source) selectParent(ctx context.Context, handle string) (*Source, error) {
	if a == nil || a.selection == nil || a.profile == nil {
		return nil, task.ErrUnavailable
	}
	if err := a.profile.available(ctx); err != nil {
		return nil, err
	}
	chat, err := a.profile.d.Chats(handle)
	if err != nil || (a.parent != nil && !sameChatTask(a.chat, chat.Binding)) {
		return nil, task.ErrIdentity
	}
	admitted, err := chat.Admission()
	if err != nil {
		return nil, task.ErrUnavailable
	}
	parent, err := admitted(a.original)
	if err != nil {
		return nil, err
	}
	next := *a
	next.chat, next.parent = chat.Binding, parent
	if err := next.RecheckParent(ctx, a.original); err != nil {
		return nil, err
	}
	return &next, nil
}

// Joined names what this turn's authority is made of. No production code calls
// it; tests, composition's included, are the only readers.
func (a *Source) Joined() (clientport.ProfileAuthority, peerport.ProfileParent) {
	return a.selection, a.parent
}

func (a *Source) Resolve(ctx context.Context, s task.Selection) (task.Binding, error) {
	return a.selection.Resolve(ctx, s)
}

func (a *Source) Recheck(ctx context.Context, b task.Binding) error {
	return a.selection.Recheck(ctx, b)
}

func (a *Source) RecheckParent(ctx context.Context, parent task.Parent) error {
	if a == nil || a.profile == nil || a.parent == nil {
		return task.ErrUnavailable
	}
	if err := a.profile.available(ctx); err != nil {
		return err
	}
	if err := a.parent.RecheckParent(ctx, parent); err != nil {
		return err
	}
	return a.profile.available(ctx)
}

// External Parent IDs are independent of Chat IDs. The actual initial Chat
// association is retained; an active unrelated Chat must not replace it. The
// existing Chat owner still decides whether this exact new turn is current.
func sameChatTask(old, next peerport.ProfileChatBinding) bool {
	if old.ProfileID != next.ProfileID || old.BackendGeneration != next.BackendGeneration || old.OwnerID != next.OwnerID || old.SessionID != next.SessionID || old.TaskID != next.TaskID || old.TaskEpoch != next.TaskEpoch || old.ParticipantID != next.ParticipantID || next.TurnGeneration < old.TurnGeneration {
		return false
	}
	return next.TurnGeneration > old.TurnGeneration || old == next
}

var _ peerport.Authority = (*Source)(nil)
