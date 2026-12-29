package connector

// Configured reports that the connector has everything a start needs.
func (c Connector) Configured() bool {
	return c.TunnelClient != nil && c.TunnelID != nil && c.Credential == CredentialStored
}

// AppPending reports an app check that was recorded before dispatch and not
// settled.
func (c Connector) AppPending() bool {
	return c.AppVerificationPending != nil && *c.AppVerificationPending
}

func (c Connector) runtimeUnknown() bool {
	return c.Runtime != nil && c.Runtime.State == RuntimeUnknown
}

// Uncertain reports a connector write or process of unknown outcome. A pending
// app check alone is not one: it says nothing about the key or the process.
func (s Settings) Uncertain() bool {
	return s.Connector.runtimeUnknown() || s.Connect.OutcomeUnknown && !s.Connector.AppPending()
}

// Running reports a complete connector whose saved runtime is ready under this
// build and the current generations.
func (s Settings) Running(buildID string) bool {
	runtime := s.Connector.Runtime
	return s.Connector.Configured() && runtime != nil && runtime.State == RuntimeReady && runtime.BuildID == buildID &&
		runtime.ComputerGeneration == s.Computer.Generation && runtime.ConnectorGeneration == s.Connector.Generation
}

// Answered reports that the chosen app answered over that runtime for the
// selected folder, and that no other challenge was prepared since.
func (s Settings) Answered(buildID string) bool {
	connector := s.Connector
	runtime, attachment, challenge, verified := connector.Runtime, connector.Attachment, connector.Challenge, s.Connect.Verified
	_, chosen := connector.SelectedApp()
	return s.Running(buildID) && chosen && !s.Connect.OutcomeUnknown &&
		attachment != nil && attachment.BuildID == buildID && attachment.TunnelID == *connector.TunnelID &&
		attachment.ConnectorGeneration == connector.Generation &&
		attachment.ComputerGeneration == s.Computer.Generation &&
		attachment.RuntimeGeneration == runtime.RuntimeGeneration &&
		s.Computer.Selected(attachment.WorkspaceID) &&
		verified != nil && verified.BuildID == buildID && verified.ConfigRevision == connector.Generation &&
		verified.RuntimeGeneration == runtime.RuntimeGeneration && same(verified.WorkspaceID, attachment.WorkspaceID) &&
		(challenge == nil || challenge.BuildID == buildID &&
			challenge.ComputerGeneration == s.Computer.Generation &&
			challenge.RuntimeGeneration == runtime.RuntimeGeneration &&
			challenge.ChallengeSHA256 == attachment.ChallengeSHA256)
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
	previous.Reachable = ReachabilityUnknown
	previous.Verified = nil
	previous.NeedsAction = &needsAction
	previous.Unavailable = nil
	previous.OutcomeUnknown = previous.OutcomeUnknown || connector.AppPending()
	return previous
}

// withdrawn drops the live records of a connector. The last verified proof is
// history and stays.
func withdrawn(connector Connector) Connector {
	connector.Runtime, connector.Challenge, connector.Attachment = nil, nil, nil
	return connector
}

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
