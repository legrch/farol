package turn

import (
	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// wireBinding renders the 64-bit counters as canonical decimal strings, which a
// JSON number cannot carry exactly.
func wireBinding(b conversation.Binding) wire.ChatTurnBinding {
	return wire.ChatTurnBinding{ProfileId: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerId: b.OwnerID, SessionId: b.SessionID, TaskId: b.TaskID, TaskEpoch: envelope.Decimal(b.TaskEpoch), ParticipantId: b.ParticipantID, TurnId: b.TurnID, OperationId: b.OperationID, TurnGeneration: envelope.Decimal(b.TurnGeneration)}
}

// wireHandle is a turn as the desktop sees it.
func wireHandle(id string, b turn.TurnBinding) wire.ChatHandle {
	return wire.ChatHandle{HandleId: id, Binding: wireBinding(conversation.Binding(b))}
}
