package parent

import (
	conversationct "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
)

// Workflow looks up the Chat registry only after the lifetime accepts capture.
func Workflow(chat func() Registry) peerport.WorkflowChats { return Entries(lazy{chat}) }

// A missing lifetime must be refused before its registry is looked up.
type lazy struct{ registry func() Registry }

func (l lazy) Get(handle string) (conversationct.Turn, error) { return l.registry().Get(handle) }
