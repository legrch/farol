package start

import (
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// open opens the session under a new runtime and prepares the lifecycle for its
// launch contract.
func (a *attempt) open(held connector.Settings, selected tunnel.Executable, reference string) capabilityport.ConnectionAnswer {
	deps := a.s.deps
	runtimeID := deps.IDs.NewID()
	a.effected = true
	if !a.permitted() {
		return a.withdrawn()
	}
	digest, err := connector.Intent{
		BuildID:             deps.BuildID,
		RuntimeID:           runtimeID,
		ComputerGeneration:  held.Computer.Generation,
		ConnectorGeneration: held.Connector.Generation,
	}.Digest()
	if err != nil {
		return a.end(domain.ErrConnectorStart)
	}
	request := capabilityport.StartSessionOpenParams{
		RequestID:           deps.IDs.NewID(),
		OperationID:         deps.IDs.NewID(),
		RuntimeID:           runtimeID,
		ComputerGeneration:  held.Computer.Generation,
		ConnectorGeneration: held.Connector.Generation,
		IntentDigest:        digest,
		RecoveryFrom:        a.from,
	}
	opened, err := deps.Session.Open(a.kept, request)
	// A session without its launch contract may be published.
	if err == nil && (opened.LaunchFile == "" || opened.LaunchSHA256 == "") {
		err = &domain.OpenError{Unknown: true}
	}
	if err != nil {
		return a.unopened(err, request)
	}
	if !a.permitted() {
		return a.withdrawn()
	}
	if err := deps.Lifecycle.Prepare(a.kept, capabilityport.LifecyclePrepareParams{
		Digest: opened.LaunchSHA256,
		Seen:   a.seen,
	}); err != nil {
		// The Stop which withdrew this start outranks its preparation.
		if !a.permitted() {
			return a.withdrawn()
		}
		return a.end(connector.ClassifyStart(connector.StartFault{
			Stage: connector.StageOpen,
			Code:  code(err),
		}).Refusal)
	}
	return a.tunnel(held, selected, reference, opened)
}

// unopened classifies the end of an open. An unknown one keeps its identities as
// the sticky runtime generation, and is never opened again.
func (a *attempt) unopened(err error, request capabilityport.StartSessionOpenParams) capabilityport.ConnectionAnswer {
	var failed *domain.OpenError
	if !errors.As(err, &failed) {
		failed = &domain.OpenError{Unknown: true}
	}
	outcome := connector.ClassifyStart(connector.FaultOf(failed))
	if outcome.Runtime == connector.RuntimeUnknown {
		a.record(outcome.Runtime, connector.LostOpenGeneration(request.RequestID, request.OperationID),
			request.ComputerGeneration)
	}
	ended := a.end(outcome.Refusal)
	if failed.Unknown || failed.Classified {
		ended.Attempt = &connection.Attempt{
			RequestID:   request.RequestID,
			OperationID: request.OperationID,
			Unknown:     failed.Unknown,
		}
	}
	return ended
}
