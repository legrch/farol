package history

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
)

// Mapping spells what a retained reply shares with a live turn, as the live
// turns spell it.
type Mapping struct {
	Binding  func(turn.TurnBinding) *chatv1.TurnBinding
	Evidence func(selection.Evidence) *chatv1.TurnEvidence
}
