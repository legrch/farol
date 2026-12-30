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

// Entries reads the registry entry a captured workflow is held to.
func Entries(turns Registry) peerport.WorkflowChats {
	return func(handle string) (peerport.WorkflowChat, error) {
		entry, err := turns.Get(handle)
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

// Registry is the Chat entry of the retained turns.
type Registry interface {
	Get(string) (conversationct.Turn, error)
}

// Retained projects a Chat lookup for profile admission. A failed lookup
// has no conversation whose admission can be borrowed.
func Retained(turns Registry) peerport.ProfileChats {
	return Chats(func(handle string) (Turn, error) {
		turn, err := turns.Get(handle)
		if err != nil {
			return Turn{}, err
		}
		return Turn{Binding: turn.Binding, Admission: turn.Conversation.Admission}, nil
	})
}
