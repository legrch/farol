package bind

import (
	"connectrpc.com/connect/v2"
	evidencerpc "github.com/legrch/farol/apps/engine/modules/computer/rpc/evidence"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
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
