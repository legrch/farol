package connector

// ObserveRuntime saves what a start or probe saw. It needs a configured
// connector and the current Computer generation. An unknown observation sets
// the flag; no observation clears it.
func ObserveRuntime(settings Settings, observed RuntimeObservation, now string) (Delta, error) {
	connector := settings.Connector
	if !connector.Configured() || observed.ComputerGeneration != settings.Computer.Generation {
		return Delta{}, RefusedInput
	}
	next := settings
	next.Revision++
	next.Connector.Runtime = &Runtime{
		RuntimeObservation: observed, ConnectorGeneration: connector.Generation, ObservedAt: now,
	}
	next.Connector.Challenge, next.Connector.Attachment = nil, nil

	reachable, action := Unreachable, "Run connector repair, then check readiness again."
	switch observed.State {
	case RuntimeReady:
		reachable, action = Reachable, "Verify the ChatGPT attachment with a one-time challenge."
	case RuntimeUnknown:
		reachable, action = ReachabilityUnknown, "Inspect the connector before deliberately starting it again."
	}
	next.Connect.Visited, next.Connect.Skipped, next.Connect.Configured = true, false, true
	next.Connect.Reachable = reachable
	next.Connect.Verified = nil
	next.Connect.NeedsAction = &action
	next.Connect.Unavailable = nil
	next.Connect.OutcomeUnknown = observed.State == RuntimeUnknown ||
		settings.Connect.OutcomeUnknown || connector.AppPending()
	return Apply(settings, next, false)
}
