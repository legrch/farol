package bind

import (
	"connectrpc.com/connect/v2"
	deliveryrpc "github.com/legrch/farol/apps/engine/modules/release/rpc/delivery"
	"github.com/legrch/farol/gen/release/v1/releasev1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Delivery is the work that brings updates in and removes what they leave, where
// this launch has updates; delivery is nil where it has none.
func Delivery(delivery *deliveryrpc.Server) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { delivery.Register(server) },
		Procedures: []string{
			releasev1connect.DeliveryServiceBeginProcedure,
			releasev1connect.DeliveryServiceWaitProcedure,
			releasev1connect.DeliveryServiceCancelProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(delivery != nil, func() map[string]envelope.Method { return deliveryrpc.Methods(opened) })}
		},
	}
}
