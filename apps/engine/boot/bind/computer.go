package bind

import (
	"context"

	"connectrpc.com/connect/v2"
	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	custodyapp "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	hostapp "github.com/legrch/farol/apps/engine/modules/computer/app/services/host"
	checkrpc "github.com/legrch/farol/apps/engine/modules/computer/rpc/check"
	custodyrpc "github.com/legrch/farol/apps/engine/modules/computer/rpc/custody"
	evidencerpc "github.com/legrch/farol/apps/engine/modules/computer/rpc/evidence"
	hostrpc "github.com/legrch/farol/apps/engine/modules/computer/rpc/host"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Support is the support report, where this launch has a publisher of it. claim
// spends the operation ID of a report.
func Support(publisher evidencerpc.Publisher, claim func(string) error) invocation.Group {
	return invocation.Group{
		Register:   func(server *connect.Server) { evidencerpc.New(publisher).Register(server) },
		Procedures: []string{computerv1connect.EvidenceServiceExportProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(publisher != nil, func() map[string]envelope.Method { return evidencerpc.Methods(opened, claim) })}
		},
	}
}

// Custody is the connector key and the app verification, where this launch has
// their owner. Every answer carries what state reads; claim spends an effect's
// operation ID.
func Custody(custody *custodyapp.Service, state func(context.Context) (wire.SettingsDocumentState, error), claim func(string) error) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { custodyrpc.New(custody, state).Register(server) },
		Procedures: []string{
			computerv1connect.CustodyServiceConfigureProcedure,
			computerv1connect.CustodyServiceBeginProcedure,
			computerv1connect.CustodyServiceClaimProcedure,
			computerv1connect.CustodyServiceClearProcedure,
			computerv1connect.CustodyServiceAttachProcedure,
			computerv1connect.CustodyServiceSettleProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(custody != nil, func() map[string]envelope.Method { return custodyrpc.Methods(opened, claim) })}
		},
	}
}

// Check is the explicit connection check. A launch without its store has it all
// the same and refuses every request as store-unavailable.
func Check(owner *connectorsvc.ConnectionCheckOwner) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { checkrpc.ForOwner(owner).Register(server) },
		Procedures: []string{
			computerv1connect.CheckServiceClaimProcedure,
			computerv1connect.CheckServicePrepareProcedure,
			computerv1connect.CheckServiceAdvanceProcedure,
			computerv1connect.CheckServiceObserveProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{checkrpc.Methods(opened)}
		},
	}
}

// Host is the facts the desktop pushes, where this launch has their owner.
func Host(facts *hostapp.Service) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { hostrpc.New(facts).Register(server) },
		Procedures: []string{
			computerv1connect.HostServicePushProcedure,
			computerv1connect.HostServiceEnterProcedure,
			computerv1connect.HostServiceLeaveProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(facts != nil, func() map[string]envelope.Method { return hostrpc.Methods(opened) })}
		},
	}
}
