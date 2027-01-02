// Package claude exposes the local state to the owner on the desktop pipe.
package claude

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	claudesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/claude"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

type observer interface {
	ObserveClaude(context.Context, claudesvc.ObserveClaudeQuery) (*claudesvc.ObserveClaudeResult, error)
}

type Server struct {
	observer observer
}

func New(observer observer) *Server {
	return &Server{observer: observer}
}

func (s *Server) Register(server *connect.Server) {
	computerv1connect.RegisterClaudeServiceHandler(server, s)
}

func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"computer.claude.observe": observing.Read(invocation.Refused).Beside(),
	})
}
