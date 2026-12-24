package conversation

import (
	conversationct "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// wireBinding renders the 64-bit counters as canonical decimal strings, which a
// JSON number cannot carry exactly.
func wireBinding(binding conversationct.Binding) wire.ChatTurnBinding {
	return wire.ChatTurnBinding{ProfileId: binding.ProfileID, BackendGeneration: binding.BackendGeneration, OwnerId: binding.OwnerID, SessionId: binding.SessionID, TaskId: binding.TaskID, TaskEpoch: desktop.Decimal(binding.TaskEpoch), ParticipantId: binding.ParticipantID, TurnId: binding.TurnID, OperationId: binding.OperationID, TurnGeneration: desktop.Decimal(binding.TurnGeneration)}
}
