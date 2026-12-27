// Package conversation is the typed inbound adapter of the saved conversation:
// what a start reads and what a reset removes. What a finished task keeps is
// chat.task.finish. None of the methods is concurrent, so the answers leave in
// the order of the changes. The desktop app shows the last one and sends nothing
// over an unknown one.
//
// An "ok" answer is done, a "refused" one wrote nothing and an "unknown" one may
// have written; a start that fails after it set its record aside is the one
// exception (the service's doc). No request names where the record is kept.
package conversation

import (
	"errors"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	saved "github.com/legrch/farol/apps/engine/modules/chat/app/services/conversation"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Server holds the one owner of the saved conversation.
type Server struct{ saved *saved.Service }

// New returns the server over owner.
func New(owner *saved.Service) *Server { return &Server{owner} }

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	chatv1connect.RegisterConversationServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones.
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"chat.conversation.recover": recovering.Effect(refusal),
		"chat.conversation.remove":  removing.Effect(refusal),
	})
}

// Told is the wire spelling of what is known of the conversation. The prepared
// task answers with the same one.
func Told(known client.Known) wire.ChatSaved { return spelled(told(known)) }

func told(known client.Known) *chatv1.Saved {
	return &chatv1.Saved{View: string(known.State), Continuity: string(known.Continuity), Refusal: optional(string(known.Refusal))}
}

func shown(out *chatv1.Saved) (any, error) { return spelled(out), nil }

func spelled(out *chatv1.Saved) wire.ChatSaved {
	answer := wire.ChatSaved{View: out.GetView(), Continuity: out.GetContinuity(), Refusal: out.Refusal, Address: out.Address, Dismissed: out.Dismissed}
	if out.GetSetAside() {
		answer.SetAside = &out.SetAside
	}
	return answer
}

func optional(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}

// ended is the refusal of a call that ended before the owner was asked: nothing
// was written.
func ended[Body any](*Body) error { return saved.ErrUnavailable }

// refusal is the closed answer to a change that was not done. The code is the
// failure's own; its kind says whether something may have been written. Any
// other failure stays an error, which the server reports as unknown.
func refusal(err error) (*envelope.Outcome, error) {
	var own *failure.Error
	if !errors.As(err, &own) {
		return nil, err
	}
	status := "refused"
	if own.Kind() == failure.Unknown {
		status = "unknown"
	}
	return &envelope.Outcome{Status: status, Code: own.Code()}, nil
}
