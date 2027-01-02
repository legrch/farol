package connector

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var polling = invocation.Call[wire.ComputerConnectorPollingRequest, *computerv1.ConnectorPollingState]{
	Response: "ComputerConnectorPollingState",
	Ended:    ended[wire.ComputerConnectorPollingRequest],
}

// Polling judges the client's own poll counters. The desktop's pipe alone has it:
// the endpoint of a slot never receives this diagnostic input. It changes no
// journal, proof or lifetime.
func (s *Server) Polling(ctx context.Context, in *computerv1.ConnectorPollingRequest) (*computerv1.ConnectorPollingState, error) {
	samples := in.GetSamples()
	observed, err := s.session.Polling(ctx, capabilityport.ConnectionPollingParams{
		Binding:           binding(in.GetBinding()),
		Cycles:            samples.Cycles,
		Failures:          samples.Errors,
		LastSuccessMillis: samples.LastSuccessMillis,
	})
	if err != nil {
		return nil, err
	}
	return &computerv1.ConnectorPollingState{
		Binding:          in.GetBinding(),
		State:            observed.State,
		ObservedAtMillis: observed.ObservedAtMillis,
		Cycles:           observed.Cycles,
		Errors:           observed.Errors,
		AgeSeconds:       observed.AgeSeconds,
	}, nil
}
