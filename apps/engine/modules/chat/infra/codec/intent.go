package codec

import (
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// turnRecord and retainedRecord have no tags: the journal already holds digests
// of these names. Ordinary new and followed turns keep version 1.
type turnRecord struct {
	Version int
	Binding turn.TurnBinding
	Target  conversation.Target
	Prompt  string
}

type retainedRecord struct {
	Version     int
	Binding     turn.TurnBinding
	Target      conversation.Target
	Prompt      string
	Predecessor capability.HistoryPredecessorView
}

func (Lifecycle) TurnIntent(binding turn.TurnBinding, target conversation.Target, prompt string) ([]byte, error) {
	return json.Marshal(turnRecord{1, binding, target, prompt})
}

// RetainedIntent binds the retained lineage to the new turn without its payload.
func (Lifecycle) RetainedIntent(binding turn.TurnBinding, target conversation.Target, prompt string, predecessor capability.HistoryPredecessorView) ([]byte, error) {
	return json.Marshal(retainedRecord{2, binding, target, prompt, predecessor})
}
