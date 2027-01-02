package container

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	connectioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connection"
	sessioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	ownersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/owner"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	connectionrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connection"
	connectorrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	mutationrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/mutation"
	ownerrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/owner"
	processrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/process"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// ConnectionCalls is the connector's life, where this launch has its owner. An answer
// with the settings carries what state reads. The claim spends a command's
// operation ID. A desktop that is gone abandons what a start waits for.
func ConnectionCalls(linked *connectioncap.Capability, state func(context.Context) (*computerv1.SettingsState, error),
	claim func(string) error) invocation.Group {
	abandon := func() { linked.Abandon(context.Background()) }
	return invocation.Group{
		Register: func(server *connect.Server) { connectionrpc.New(linked, state).Register(server) },
		Procedures: []string{
			computerv1connect.ConnectionServiceStartProcedure,
			computerv1connect.ConnectionServiceStopProcedure,
			computerv1connect.ConnectionServiceConnectProcedure,
			computerv1connect.ConnectionServiceSignalProcedure,
			computerv1connect.ConnectionServiceResumeProcedure,
			computerv1connect.ConnectionServiceObserveProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(linked != nil, func() map[string]envelope.Method { return connectionrpc.Methods(opened, claim, abandon) })}
		},
	}
}

// ConnectorCalls is the session of the connector as the desktop observes it over
// whatever slot is current, in a launch that has a connector.
func ConnectorCalls[A any](attached *sessioncap.Capability[A]) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { connectorrpc.New(attached, nil).Register(server) },
		Procedures: []string{
			computerv1connect.ConnectorServiceHealthProcedure,
			computerv1connect.ConnectorServicePollingProcedure,
			computerv1connect.ConnectorServiceObserveVerificationProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(attached != nil, func() map[string]envelope.Method { return connectorrpc.Methods(opened) })}
		},
	}
}

// SlotConnectorCalls opens the verification of one connector slot on a registry of its
// own, which lives as long as the slot.
func SlotConnectorCalls[A any](attached *sessioncap.Capability[A], slot sessioncap.SlotHandle) (map[string]envelope.Method, error) {
	return invocation.Open(invocation.Group{
		Register: func(server *connect.Server) { connectorrpc.New(attached, slot).Register(server) },
		Procedures: []string{
			computerv1connect.ConnectorServiceObserveVerificationProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{connectorrpc.Methods(opened)}
		},
	})
}

// MutationCalls is the writes of one connector slot.
func MutationCalls(commands func() *mutationsvc.Service, slot capabilityport.Slot, check func(context.Context, identity.Execution) error) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) {
			mutationrpc.New(func() mutationsvc.Slotted { return mutationsvc.For(commands(), slot) }, slot, check).Register(server)
		},
		Procedures: []string{
			computerv1connect.MutationServiceWriteProcedure,
			computerv1connect.MutationServiceEditProcedure,
			computerv1connect.MutationServiceRemoveProcedure,
			computerv1connect.MutationServiceReadProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{mutationrpc.Methods(opened)}
		},
	}
}

// SlotMutationCalls opens the writes of one slot on a registry of their own, which
// lives as long as the slot.
func SlotMutationCalls(commands func() *mutationsvc.Service, slot capabilityport.Slot, check func(context.Context, identity.Execution) error) (map[string]envelope.Method, error) {
	return invocation.Open(MutationCalls(commands, slot, check))
}

// ProcessCalls is the commands of one connector slot over its selected shell.
func ProcessCalls(commands func() *processsvc.Service, slot capabilityport.Slot, check func(context.Context, identity.Execution) error, selected capabilityport.ShellSelector) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) {
			processrpc.New(func() processsvc.Slotted { return processsvc.For(commands(), slot, selected) }, slot, check).Register(server)
		},
		Procedures: []string{
			computerv1connect.ProcessServiceStartProcedure,
			computerv1connect.ProcessServiceReadProcedure,
			computerv1connect.ProcessServiceInputProcedure,
			computerv1connect.ProcessServiceListProcedure,
			computerv1connect.ProcessServiceCancelProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{processrpc.Methods(opened)}
		},
	}
}

// SlotProcessCalls opens the commands of one slot on a registry of their own, which
// lives as long as the slot.
func SlotProcessCalls(commands func() *processsvc.Service, slot capabilityport.Slot, check func(context.Context, identity.Execution) error, selected capabilityport.ShellSelector) (map[string]envelope.Method, error) {
	return invocation.Open(ProcessCalls(commands, slot, check, selected))
}

// OwnedCommandCalls opens the desktop owner's commands over the root ledger.
func OwnedCommandCalls(c *Connector) invocation.Group {
	commands := ownersvc.New(complete(ownersvc.Deps{
		Commands:  c.Commands(),
		Deadlines: systemclock.System{},
	}))
	return invocation.Group{
		Register:   func(server *connect.Server) { ownerrpc.New(commands).Register(server) },
		Procedures: []string{computerv1connect.OwnerServiceListProcedure, computerv1connect.OwnerServiceStopProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{ownerrpc.Methods(opened)}
		},
	}
}
