package turn

import (
	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// wireBinding renders the 64-bit counters as canonical decimal strings, which a
// JSON number cannot carry exactly.
func wireBinding(b conversation.Binding) wire.ChatTurnBinding {
	return wire.ChatTurnBinding{ProfileId: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerId: b.OwnerID, SessionId: b.SessionID, TaskId: b.TaskID, TaskEpoch: desktop.Decimal(b.TaskEpoch), ParticipantId: b.ParticipantID, TurnId: b.TurnID, OperationId: b.OperationID, TurnGeneration: desktop.Decimal(b.TurnGeneration)}
}
