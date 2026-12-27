package bind

import (
	"connectrpc.com/connect/v2"
	routeapp "github.com/legrch/farol/apps/engine/modules/task/app/services/route"
	codexrpc "github.com/legrch/farol/apps/engine/modules/task/rpc/codex"
	routerpc "github.com/legrch/farol/apps/engine/modules/task/rpc/route"
	"github.com/legrch/farol/gen/task/v1/taskv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Codex is the search for the local Codex, which every launch has.
func Codex(discovery codexrpc.Discovery) invocation.Group {
	return invocation.Group{
		Register:   func(server *connect.Server) { codexrpc.New(discovery).Register(server) },
		Procedures: []string{taskv1connect.CodexServiceDiscoverProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{codexrpc.Methods(opened)}
		},
	}
}

// Route is the approval of the Codex route, where this launch has a connection.
// claim spends an effect's operation ID.
func Route(routes *routeapp.Service, claim func(string) error) invocation.Group {
	return invocation.Group{
		Register:   func(server *connect.Server) { routerpc.New(routes).Register(server) },
		Procedures: []string{taskv1connect.RouteServiceApproveProcedure, taskv1connect.RouteServiceRevokeProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(routes != nil, func() map[string]envelope.Method { return routerpc.Methods(opened, claim) })}
		},
	}
}
