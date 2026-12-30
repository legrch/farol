package bind

import (
	"connectrpc.com/connect/v2"
	handoffapp "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	modelapp "github.com/legrch/farol/apps/engine/modules/task/app/services/model"
	registryapp "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	routeapp "github.com/legrch/farol/apps/engine/modules/task/app/services/route"
	selectionapp "github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	codexrpc "github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/codex"
	delegationrpc "github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/delegation"
	handoffrpc "github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/handoff"
	modelrpc "github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/model"
	policyrpc "github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/policy"
	registryrpc "github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/registry"
	routerpc "github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/route"
	selectionrpc "github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/selection"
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

// Model opens the profile edit only for a launch that owns settings.
func Model(owner *modelapp.Service, claim func(string) error) invocation.Group {
	return invocation.Group{
		Register:   func(server *connect.Server) { modelrpc.New(owner).Register(server) },
		Procedures: []string{taskv1connect.ModelServiceRollbackProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(owner != nil, func() map[string]envelope.Method { return modelrpc.Methods(opened, claim) })}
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

// Selection is the selected Codex read of one connector slot, where the launch
// has one that could be sealed and named.
func Selection(slot *selectionapp.Slot) invocation.Group {
	return invocation.Group{
		Register:   func(server *connect.Server) { selectionrpc.New(slot).Register(server) },
		Procedures: []string{taskv1connect.SelectionServiceReadProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(selectionrpc.Selection(slot) != nil, func() map[string]envelope.Method { return selectionrpc.Methods(opened) })}
		},
	}
}

// Handoff is the tasks that no Chat turn started, for one connector slot: what the
// owner granted decides which of the methods it has.
func Handoff(tasks *handoffapp.Connector) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { handoffrpc.New(tasks).Register(server) },
		Procedures: []string{
			taskv1connect.HandoffServiceCatalogueProcedure, taskv1connect.HandoffServiceListProcedure,
			taskv1connect.HandoffServiceStatusProcedure, taskv1connect.HandoffServiceResultProcedure,
			taskv1connect.HandoffServiceOperationProcedure, taskv1connect.HandoffServiceCreateProcedure,
			taskv1connect.HandoffServiceMessageProcedure, taskv1connect.HandoffServiceContinueProcedure,
			taskv1connect.HandoffServiceStopProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{
				envelope.When(tasks.Sees(), func() map[string]envelope.Method { return handoffrpc.Reads(opened) }),
				envelope.When(tasks.Creates(), func() map[string]envelope.Method { return handoffrpc.Starts(opened) }),
				envelope.When(tasks.Controls(), func() map[string]envelope.Method { return handoffrpc.Changes(opened) }),
			}
		},
	}
}

// HandoffOwner is the same tasks for their owner, where this launch has a handoff.
func HandoffOwner(owned *handoffapp.Desktop) invocation.Group {
	return invocation.Group{
		Register:   func(server *connect.Server) { handoffrpc.NewOwner(owned).Register(server) },
		Procedures: []string{taskv1connect.OwnerServiceListProcedure, taskv1connect.OwnerServiceReleaseProcedure, taskv1connect.OwnerServiceStopProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(owned != nil, func() map[string]envelope.Method { return handoffrpc.OwnerMethods(opened) })}
		},
	}
}

// Delegation is the coding task of a selected Chat turn, over the address book of
// the turns, where there is one. No launch serves it yet: starting and continuing
// a task from a chat will.
func Delegation[T any](surface *delegationrpc.Surface[T]) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { delegationrpc.New(surface).Register(server) },
		Procedures: []string{
			taskv1connect.DelegationServiceResolveProcedure, taskv1connect.DelegationServiceCreateProcedure,
			taskv1connect.DelegationServiceContinueProcedure, taskv1connect.DelegationServiceResumeProcedure,
			taskv1connect.DelegationServiceMessageProcedure, taskv1connect.DelegationServiceObserveProcedure,
			taskv1connect.DelegationServiceStatusProcedure, taskv1connect.DelegationServiceResultProcedure,
			taskv1connect.DelegationServiceOperationProcedure, taskv1connect.DelegationServiceObservationProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(surface.Composed(), func() map[string]envelope.Method { return delegationrpc.Methods(opened) })}
		},
	}
}
