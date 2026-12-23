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
