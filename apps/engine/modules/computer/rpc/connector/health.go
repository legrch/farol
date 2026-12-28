package connector

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var judging = invocation.Call[wire.ComputerConnectorHealthRequest, *computerv1.ConnectorHealthState]{
	Request: "ComputerConnectorHealthRequest", Response: "ComputerConnectorHealthState", Ended: ended[wire.ComputerConnectorHealthRequest],
}

// Health judges the health the desktop read. The desktop's pipe alone has it: no
// observation publishes authority, renews an approval, verifies a connector or
// changes an unknown effect or its lifetime.
func (s *Server) Health(ctx context.Context, in *computerv1.ComputerConnectorHealthRequest) (*computerv1.ConnectorHealthState, error) {
	read, err := Snapshot(in.GetSnapshot())
	if err != nil {
		return nil, err
	}
	observed, err := s.session.Health(ctx, service.HealthQuery{Binding: binding(in.GetBinding()), ExpectedInstanceID: in.GetExpectedInstanceId(), Snapshot: read})
	if err != nil {
		return nil, err
	}
	answer := &computerv1.ConnectorHealthState{Binding: in.GetBinding(), ExpectedInstanceId: in.GetExpectedInstanceId(),
		State: observed.State, Reason: observed.Reason, LocalReady: observed.LocalReady,
		ObservedAtMillis: observed.ObservedAtMillis, ValidUntilMillis: observed.ValidUntilMillis,
		LastPollSuccessMillis: observed.LastPollSuccessMillis, LastResponseAcceptedMillis: observed.LastResponseAcceptedMillis,
		NextRetryMillis: observed.NextRetryMillis}
	if read != nil {
		answer.SampleAtMillis = &read.SnapshotAtMillis
	}
	return answer, nil
}
