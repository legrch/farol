package parent

import (
	chatct "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/admission"
	conversationct "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Turn is one retained Chat turn as the composition's registry publishes it.
type Turn struct {
	Binding   conversationct.Binding
	Admission func() (*chatct.Current, error)
}

// Chats selects parents over the actual retained conversations of a registry.
func Chats(registry func(handle string) (Turn, error)) peerport.ProfileChats {
	return func(handle string) (peerport.ProfileChat, error) {
		turn, err := registry(handle)
		if err != nil {
			return peerport.ProfileChat{}, err
		}
		b := turn.Binding
		return peerport.ProfileChat{
			Binding: chatBinding(b),
			Admission: func() (func(task.Parent) (peerport.ProfileParent, error), error) {
				current, err := turn.Admission()
				if err != nil {
					return nil, err
				}
				return func(parent task.Parent) (peerport.ProfileParent, error) {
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

func chatBinding(b conversationct.Binding) peerport.ProfileChatBinding {
	return peerport.ProfileChatBinding{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID,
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
func Entries(registry func(handle string) (Entry, error)) peerport.WorkflowChats {
	return func(handle string) (peerport.WorkflowChat, error) {
		entry, err := registry(handle)
		if err != nil {
			return peerport.WorkflowChat{}, err
		}
		out := peerport.WorkflowChat{ID: entry.ID, Binding: chatBinding(entry.Binding)}
		// A typed nil would read as a present conversation.
		if entry.Conversation != nil {
			out.Conversation = entry.Conversation
		}
		return out, nil
	}
}
