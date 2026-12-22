package parent

import (
	chatct "github.com/legrch/farol/modules/chat/contracts/admission"
	conversationct "github.com/legrch/farol/modules/chat/contracts/conversation"
	"github.com/legrch/farol/modules/task/app/port"
	"github.com/legrch/farol/modules/task/domain/task"
)

// Turn is one retained Chat turn as the composition's registry publishes it.
type Turn struct {
	Binding   conversationct.Binding
	Admission func() (*chatct.Current, error)
}

// Chats selects parents over the actual retained conversations of a registry.
func Chats(registry func(handle string) (Turn, error)) port.ProfileChats {
	return func(handle string) (port.ProfileChat, error) {
		turn, err := registry(handle)
		if err != nil {
			return port.ProfileChat{}, err
		}
		b := turn.Binding
		return port.ProfileChat{
			Binding: port.ProfileChatBinding{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID,
				TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, OperationID: b.OperationID, TurnGeneration: b.TurnGeneration},
			Admission: func() (func(task.Parent) (port.ProfileParent, error), error) {
				current, err := turn.Admission()
				if err != nil {
					return nil, err
				}
				return func(parent task.Parent) (port.ProfileParent, error) {
					peer, err := New(current, Selection{Parent: parent, Binding: Binding{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID}})
					if err != nil {
						return nil, err
					}
					return peer, nil
				}, nil
			},
		}, nil
	}
}
