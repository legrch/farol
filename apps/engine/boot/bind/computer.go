package bind

import (
	"context"

	"connectrpc.com/connect/v2"
	custodyapp "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	custodyrpc "github.com/legrch/farol/apps/engine/modules/computer/rpc/custody"
	evidencerpc "github.com/legrch/farol/apps/engine/modules/computer/rpc/evidence"
	settingsrpc "github.com/legrch/farol/apps/engine/modules/computer/rpc/settings"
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
	mapping := custodyrpc.Mapping{State: settingsrpc.Shown}
	return invocation.Group{
		Register: func(server *connect.Server) { custodyrpc.New(custody, settingsrpc.Reading(state)).Register(server) },
		Procedures: []string{
			computerv1connect.CustodyServiceConfigureProcedure,
			computerv1connect.CustodyServiceBeginProcedure,
			computerv1connect.CustodyServiceClaimProcedure,
			computerv1connect.CustodyServiceClearProcedure,
			computerv1connect.CustodyServiceAttachProcedure,
			computerv1connect.CustodyServiceSettleProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(custody != nil, func() map[string]envelope.Method { return custodyrpc.Methods(opened, claim, mapping) })}
		},
	}
}
