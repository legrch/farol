package connector

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// Configured reports that the connector has everything a start needs.
func (c Connector) Configured() bool {
	return c.TunnelClient != nil && c.TunnelID != nil && c.Credential == CredentialStored
}

func (c Connector) runtimeUnknown() bool {
	return c.Runtime != nil && c.Runtime.State == RuntimeUnknown
}

// RuntimeUnknown is a connector process of unknown outcome.
func (s Settings) RuntimeUnknown() bool {
	return s.Connector.runtimeUnknown()
}

// Uncertain reports a connector write or process of unknown outcome.
func (s Settings) Uncertain() bool {
	return s.Connector.runtimeUnknown() || s.Connect.OutcomeUnknown
}

// Running reports a complete connector whose saved runtime is ready under this
// build and the current generations.
func (s Settings) Running(buildID string) bool {
	runtime := s.Connector.Runtime
	return s.Connector.Configured() && runtime != nil && runtime.State == RuntimeReady && runtime.BuildID == buildID &&
		runtime.ComputerGeneration == s.Computer.Generation && runtime.ConnectorGeneration == s.Connector.Generation
}

// Answered reports that Setup may finish: that connector runs, an app is chosen,
// no outcome is unknown and ChatGPT called Farol.
func (s Settings) Answered(buildID string) bool {
	_, chosen := s.Connector.SelectedApp()
	return s.Running(buildID) && chosen && !s.Connect.OutcomeUnknown && s.Connector.Confirmed()
}

// pendingReadiness is the Connect step a connector change leaves behind. The
// unknown flag is carried forward, never derived away, so a change that does
// not own it cannot clear it. An empty needsAction picks the next setup step.
func pendingReadiness(previous Readiness, connector Connector, needsAction string) Readiness {
	if needsAction == "" {
		switch {
		case connector.TunnelClient == nil:
			needsAction = "Choose the verified tunnel-client executable."
		case connector.TunnelID == nil:
			needsAction = "Enter the OpenAI tunnel ID."
		case connector.Credential == CredentialMissing:
			needsAction = "Store the tunnel runtime key in the private connector store."
		default:
			needsAction = "Start the connector and check readiness."
		}
	}
	previous.Configured = connector.Configured()
	previous.Reachable = snapshot.ReachUnknown
	previous.NeedsAction = &needsAction
	previous.Unavailable = nil
	return previous
}

// withdrawn drops the live records of a connector.
func withdrawn(connector Connector) Connector {
	connector.Runtime = nil
	return connector
}

// ObserveRuntime saves what a start or probe saw. It needs a configured
// connector and the current Computer generation. An unknown observation sets
// the flag; no observation clears it.
func ObserveRuntime(settings Settings, observed RuntimeObservation, now string) (Delta, error) {
	connector := settings.Connector
	if !connector.Configured() || observed.ComputerGeneration != settings.Computer.Generation {
		return Delta{}, domain.ErrConnectorInput
	}
	next := settings
	next.Revision++
	next.Connector.Runtime = &Runtime{
		RuntimeObservation:  observed,
		ConnectorGeneration: connector.Generation,
		ObservedAt:          now,
	}

	reachable, action := snapshot.Unreachable, "Run connector repair, then check readiness again."
	switch observed.State {
	case RuntimeReady:
		reachable, action = snapshot.Reachable, "Test the app in ChatGPT."
	case RuntimeUnknown:
		reachable, action = snapshot.ReachUnknown, "Inspect the connector before deliberately starting it again."
	}
	next.Connect.Visited, next.Connect.Skipped, next.Connect.Configured = true, false, true
	next.Connect.Reachable = reachable
	next.Connect.NeedsAction = &action
	if observed.State == RuntimeReady && connector.Confirmed() {
		next.Connect.NeedsAction = nil
	}
	next.Connect.Unavailable = nil
	next.Connect.OutcomeUnknown = observed.State == RuntimeUnknown || settings.Connect.OutcomeUnknown
	return Apply(settings, next, false)
}
