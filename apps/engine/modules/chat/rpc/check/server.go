// Package check is the typed inbound adapter of the check that the owner starts by
// hand: the chat.check.* methods over its one owner. None of them is concurrent,
// so the answers leave in the order of the changes. The desktop app drives the
// page between them and is their caller.
//
// An "ok" answer is done, a "refused" one wrote and permitted nothing and an
// "unknown" one may have written. A done intent permits the one Send only where
// it says granted.
package check

import (
	"errors"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/check"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Mapping is how the ledger's own adapter spells a record. Composition supplies
// it.
type Mapping struct {
	Record func(operation.Record) *chatv1.OperationRecord
	Shown  func(*chatv1.OperationRecord) wire.ChatOperationRecord
}

// Server holds the one owner of the check.
type Server struct {
	checks  *service.Service
	mapping Mapping
}

// New returns the server over checks.
func New(checks *service.Service, mapping Mapping) *Server { return &Server{checks, mapping} }

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	chatv1connect.RegisterCheckServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones.
func Methods(opened map[string]rpc.Method, mapping Mapping) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"chat.check.begin":  beginning.Effect(refusal),
		"chat.check.intent": intending.Effect(refusal),
		"chat.check.finish": finishing(mapping).Effect(refusal),
	})
}

// left is the refusal of a call that ended before the owner was asked: the
// owner's own answer to a caller that left, and nothing was written.
func left[Body any](*Body) error { return service.ErrUnavailable }

// refusal is the closed answer to a call that was not done. The code is the
// failure's own; its kind says whether something may have been written. Any
// other failure stays an error, which the server reports as unknown.
func refusal(err error) (*envelope.Outcome, error) {
	var own *failure.Error
	if !errors.As(err, &own) {
		return nil, err
	}
	status := "unknown"
	if own.Kind() == failure.Refused {
		status = "refused"
	}
	return &envelope.Outcome{Status: status, Code: own.Code()}, nil
}
