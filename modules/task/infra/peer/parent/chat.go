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
			Binding: chatBinding(b),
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

func chatBinding(b conversationct.Binding) port.ProfileChatBinding {
	return port.ProfileChatBinding{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID,
		TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, OperationID: b.OperationID, TurnGeneration: b.TurnGeneration}
}

// Entry is one retained Chat turn with the conversation object itself, which a
// workflow compares by identity.
type Entry struct {
	ID           string
	Binding      conversationct.Binding
	Conversation *conversationct.Handle
}

// Entries reads the registry entry a captured workflow is held to.
func Entries(registry func(handle string) (Entry, error)) port.WorkflowChats {
	return func(handle string) (port.WorkflowChat, error) {
		entry, err := registry(handle)
		if err != nil {
			return port.WorkflowChat{}, err
		}
		out := port.WorkflowChat{ID: entry.ID, Binding: chatBinding(entry.Binding)}
		// A typed nil would read as a present conversation.
		if entry.Conversation != nil {
			out.Conversation = entry.Conversation
		}
		return out, nil
	}
}
