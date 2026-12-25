package connector

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
)

// Sessions is the session service's side of the connector slot's host
// operations.
type Sessions interface {
	Open(context.Context, session.OpenCommand) (*session.OpenResult, error)
	Close(context.Context, session.CloseCommand) (*session.CloseResult, error)
	Settle(context.Context, session.SettleCommand) (*session.SettleResult, error)
	OpenLimit(context.Context, session.OpenLimitQuery) (*session.OpenLimitResult, error)
	CurrentStopBinding(context.Context, session.CurrentStopBindingQuery) (*session.CurrentStopBindingResult, error)
	VerifyOriginalClose(context.Context, session.VerifyOriginalCloseQuery) (*session.VerifyOriginalCloseResult, error)
}

// Host is the connector slot as the host pipe and the original Stop owner
// call it: Open and Close over the wire, and the evidence of the original
// connector. Home supplies the identity and ledger a Close records. The
// session service decides every step.
type Host struct {
	Sessions Sessions
	Home     client.ConnectorHome
}

// CurrentStopBinding captures the active original Go connector before C7
// durable Stop admission. It exposes no endpoint token or new host authority.
func (h Host) CurrentStopBinding(ctx context.Context) (connectorsvc.StopConnectorBinding, error) {
	out, err := h.Sessions.CurrentStopBinding(ctx, session.CurrentStopBindingQuery{})
	if err != nil {
		return connectorsvc.StopConnectorBinding{}, err
	}
	b := out.Binding
	return connectorsvc.StopConnectorBinding{BuildID: b.BuildID, BackendGeneration: b.BackendGeneration,
		RuntimeID: b.RuntimeID, ConnectorGeneration: b.ConnectorGeneration}, nil
}

// VerifyOriginalClose proves the ORIGINAL Go close acknowledgement retained
// by this endpoint owner. It does not replay Close or infer success from idle.
func (h Host) VerifyOriginalClose(ctx context.Context, parentID, operationID, receiptDigest, backendGeneration, runtimeID string) error {
	_, err := h.Sessions.VerifyOriginalClose(ctx, session.VerifyOriginalCloseQuery{ParentID: parentID, OperationID: operationID,
		ReceiptDigest: receiptDigest, BackendGeneration: backendGeneration, RuntimeID: runtimeID})
	return err
}
