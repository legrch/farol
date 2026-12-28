package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// StopSessions is what Stops asks of the Service.
type StopSessions interface {
	CurrentStopBinding(context.Context, CurrentStopBindingQuery) (*CurrentStopBindingResult, error)
	VerifyOriginalClose(context.Context, VerifyOriginalCloseQuery) (*VerifyOriginalCloseResult, error)
}

// Stops is the evidence of the original connector as the owner of an original
// Stop reads it. The Service decides every step.
type Stops struct{ Sessions StopSessions }

var _ capability.StopConnectorEvidence = Stops{}

// CurrentStopBinding captures the active original Go connector before C7
// durable Stop admission. It exposes no endpoint token or new host authority.
func (s Stops) CurrentStopBinding(ctx context.Context) (capability.StopConnectorBinding, error) {
	out, err := s.Sessions.CurrentStopBinding(ctx, CurrentStopBindingQuery{})
	if err != nil {
		return capability.StopConnectorBinding{}, err
	}
	b := out.Binding
	return capability.StopConnectorBinding{BuildID: b.BuildID, BackendGeneration: b.BackendGeneration,
		RuntimeID: b.RuntimeID, ConnectorGeneration: b.ConnectorGeneration}, nil
}

// VerifyOriginalClose proves the ORIGINAL Go close acknowledgement retained
// by this endpoint owner. It does not replay Close or infer success from idle.
func (s Stops) VerifyOriginalClose(ctx context.Context, parentID, operationID, receiptDigest, backendGeneration, runtimeID string) error {
	_, err := s.Sessions.VerifyOriginalClose(ctx, VerifyOriginalCloseQuery{ParentID: parentID, OperationID: operationID,
		ReceiptDigest: receiptDigest, BackendGeneration: backendGeneration, RuntimeID: runtimeID})
	return err
}
