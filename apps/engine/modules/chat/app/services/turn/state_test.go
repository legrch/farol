package turn

import (
	"context"

	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

func (l *scriptedLive) WithConversation(ctx context.Context, inspect func(domainconversation.State) error) error {
	if err := l.run(ctx, "state"); err != nil {
		return err
	}
	state := l.state
	state.ProviderConversationID = l.name
	return inspect(state)
}
