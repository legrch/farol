package peer

// WorkflowChat is one retained Chat turn as a workflow holds it. Conversation is
// the actual conversation object, nil without one, so two values are equal only
// for that object with the same binding.
type WorkflowChat struct {
	ID           string
	Conversation any
	Binding      ProfileChatBinding
}

// WorkflowChats reads the registry entry of a handle afresh on every call.
type WorkflowChats func(handle string) (WorkflowChat, error)
