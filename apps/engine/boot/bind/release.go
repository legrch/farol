package bind

import (
	"context"

	"connectrpc.com/connect/v2"
	updateapp "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	deliveryrpc "github.com/legrch/farol/apps/engine/modules/release/inbound/rpc/delivery"
	updaterpc "github.com/legrch/farol/apps/engine/modules/release/inbound/rpc/update"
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

// Update is the installed updater, where this launch has updates; updater is nil
// where it has none. A desktop that is gone, or that did not get what it took, ends
// the updater's channel.
func Update(updater *updateapp.Lifetime) invocation.Group {
	lose := func() { _, _ = updater.Lose(context.Background(), updateapp.LoseCommand{}) }
	return invocation.Group{
		Register: func(server *connect.Server) { updaterpc.New(updater).Register(server) },
		Procedures: []string{
			releasev1connect.UpdateServiceOpenProcedure,
			releasev1connect.UpdateServiceStatusProcedure,
			releasev1connect.UpdateServiceCheckProcedure,
			releasev1connect.UpdateServiceManualProcedure,
			releasev1connect.UpdateServiceScheduledProcedure,
			releasev1connect.UpdateServiceDownloadProcedure,
			releasev1connect.UpdateServiceSkipProcedure,
			releasev1connect.UpdateServiceLaterProcedure,
			releasev1connect.UpdateServicePrepareProcedure,
			releasev1connect.UpdateServiceRestartProcedure,
			releasev1connect.UpdateServiceConfirmProcedure,
			releasev1connect.UpdateServiceAcknowledgeProcedure,
			releasev1connect.UpdateServiceAutomaticProcedure,
			releasev1connect.UpdateServiceOnQuitProcedure,
			releasev1connect.UpdateServiceQuitProcedure,
			releasev1connect.UpdateServiceCloseProcedure,
			releasev1connect.UpdateServiceNextProcedure,
			releasev1connect.UpdateServiceAnswerProcedure,
			releasev1connect.UpdateServiceProgressProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(updater != nil, func() map[string]envelope.Method { return updaterpc.Methods(opened, lose) })}
		},
	}
}
