package bind

import (
	"connectrpc.com/connect/v2"
	registryapp "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	routeapp "github.com/legrch/farol/apps/engine/modules/task/app/services/route"
	codexrpc "github.com/legrch/farol/apps/engine/modules/task/rpc/codex"
	policyrpc "github.com/legrch/farol/apps/engine/modules/task/rpc/policy"
	registryrpc "github.com/legrch/farol/apps/engine/modules/task/rpc/registry"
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

// Policy is the two reads of Task's model policy, which every launch has.
func Policy(owner policyrpc.Owner) invocation.Group {
	return invocation.Group{
		Register:   func(server *connect.Server) { policyrpc.New(owner).Register(server) },
		Procedures: []string{taskv1connect.PolicyServiceResolveProcedure, taskv1connect.PolicyServiceDescribeProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{policyrpc.Methods(opened)}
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

// Registry is the live tasks and what is kept of their conversations, which
// every launch has.
func Registry(tasks *registryapp.Service) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { registryrpc.New(tasks).Register(server) },
		Procedures: []string{
			taskv1connect.RegistryServiceOpenProcedure, taskv1connect.RegistryServiceReadProcedure,
			taskv1connect.RegistryServiceAdmitProcedure, taskv1connect.RegistryServiceCancelProcedure,
			taskv1connect.RegistryServiceCancelledProcedure, taskv1connect.RegistryServiceObserveProcedure,
			taskv1connect.RegistryServiceEditProcedure, taskv1connect.RegistryServiceCloseProcedure,
			taskv1connect.RegistryServiceDrainProcedure, taskv1connect.RegistryServiceStepsProcedure,
			taskv1connect.RegistryServiceRecoverContextsProcedure, taskv1connect.RegistryServiceDeleteContextProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{registryrpc.Methods(opened)}
		},
	}
}
