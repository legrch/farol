// Package task is the typed inbound adapter of the prepared ChatGPT task: the
// chat.task.* methods over its one owner. Only prepare is concurrent: it may
// wait for the files to be copied, and the others are answered meanwhile. The
// desktop app's previews are their caller.
//
// An "ok" answer is done, a "refused" one wrote and sent nothing and an
// "unknown" one may have written. A done submit permits the one Send only where
// it says granted. No answer and no code carries a prompt or a file name, save
// the facts of the files a preparation copied and the one permitted Send.
package task

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	preparedcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/prepared"
	tasksvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// Mapping is how the adapters beside this one spell what they own. Composition
// supplies it.
type Mapping struct {
	// Record is an operation as the ledger's file holds it.
	Record func(operation.Record) *chatv1.OperationRecord
	// Saved is what is known of the conversation.
	Saved func(conversation.Known) *chatv1.Saved
}

type tasks interface {
	CancelTask(context.Context, tasksvc.CancelTaskCommand) (*tasksvc.CancelTaskResult, error)
	ReadTask(context.Context, tasksvc.ReadTaskQuery) (*tasksvc.ReadTaskResult, error)
	FinishTask(context.Context, tasksvc.FinishTaskCommand) (*tasksvc.FinishTaskResult, error)
	PrepareTask(context.Context, tasksvc.PrepareTaskCommand) (*tasksvc.PrepareTaskResult, error)
	RecoverTask(context.Context) error
	SubmitTask(context.Context, tasksvc.SubmitTaskCommand) (*tasksvc.SubmitTaskResult, error)
}

// Server holds the one owner of the prepared task.
type Server struct {
	tasks   tasks
	mapping Mapping
}

func New(tasks tasks, mapping Mapping) *Server {
	return &Server{
		tasks:   tasks,
		mapping: mapping,
	}
}

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	chatv1connect.RegisterTaskServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. An effect carries an
// operation identity, which nothing here deduplicates: the desktop never resends
// a call. Prepare leaves the pipe reader, so that no other method waits for a
// disk.
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"chat.task.recover": recovery.Effect(envelope.Refusal),
		"chat.task.current": reading.Read(envelope.Refusal),
		"chat.task.prepare": preparing.Effect(envelope.Refusal).Beside(),
		"chat.task.submit":  submitting.Effect(envelope.Refusal),
		"chat.task.finish":  finishing.Effect(envelope.Refusal),
		"chat.task.cancel":  cancelling.Effect(envelope.Refusal),
	})
}

// left is the refusal of a call that ended before the owner was asked: the
// owner's own answer to a caller that left, and nothing was done.
func left[Body any](*Body) error {
	return preparedcap.ErrUnavailable
}
