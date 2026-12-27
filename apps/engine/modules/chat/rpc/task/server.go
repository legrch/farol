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
	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Mapping is how the adapters beside this one spell what they own. Composition
// supplies it.
type Mapping struct {
	// Record is an operation as the ledger's file holds it.
	Record      func(operation.Record) *chatv1.OperationRecord
	ShownRecord func(*chatv1.OperationRecord) wire.ChatOperationRecord
	// Saved is what is known of the conversation.
	Saved      func(client.Known) *chatv1.Saved
	ShownSaved func(*chatv1.Saved) wire.ChatSaved
}

// Server holds the one owner of the prepared task.
type Server struct {
	tasks   *service.Service
	mapping Mapping
}

// New returns the server over tasks.
func New(tasks *service.Service, mapping Mapping) *Server { return &Server{tasks, mapping} }

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	chatv1connect.RegisterTaskServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. An effect carries an
// operation identity, which nothing here deduplicates: the desktop never resends
// a call. Prepare leaves the pipe reader, so that no other method waits for a
// disk.
func Methods(opened map[string]rpc.Method, mapping Mapping) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"chat.task.recover": recovery.Effect(refusal),
		"chat.task.current": reading.Read(refusal),
		"chat.task.prepare": preparing.Effect(refusal).Beside(),
		"chat.task.submit":  submitting.Effect(refusal),
		"chat.task.finish":  finishing(mapping).Effect(refusal),
		"chat.task.cancel":  cancelling.Effect(refusal),
	})
}

// left is the refusal of a call that ended before the owner was asked: the
// owner's own answer to a caller that left, and nothing was done.
func left[Body any](*Body) error { return service.ErrUnavailable }
