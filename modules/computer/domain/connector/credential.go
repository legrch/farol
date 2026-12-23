package connector

// The key file is a separate durable writer. Connector use is fenced as
// outcome-unknown before it is replaced, and only the step that proves what
// happened to the file releases the fence.

// RecordCredential saves what the key store holds.
func RecordCredential(settings Settings, credential Credential) (Delta, error) {
	if settings.Uncertain() {
		return Delta{}, RefusedUnknown
	}
	connector := settings.Connector
	if connector.Credential == credential {
		return Delta{}, nil
	}
	connector.Credential = credential
	return reconfigure(settings, connector)
}

// BeginCredential fences the connector before the key file is replaced, so a
// crash cannot leave an old admission pointing at new secret bytes. It never
// starts over an unknown outcome, nor over a pending app check: beside one the
// flag reads as that check alone, and the key change would not read as uncertain.
// The desktop admits a check marked without the flag; this rule does not.
func BeginCredential(settings Settings) (Delta, error) {
	connector := settings.Connector
	if settings.Connect.OutcomeUnknown || connector.runtimeUnknown() || connector.AppPending() {
		return Delta{}, RefusedUnknown
	}
	next := settings
	next.Revision++
	next.Connector = withdrawn(settings.Connector)
	next.Connector.Generation++
	action := "Inspect the credential change before reconnecting."
	next.Connect.Reachable = ReachabilityUnknown
	next.Connect.Verified = nil
	next.Connect.NeedsAction = &action
	next.Connect.Unavailable = nil
	next.Connect.OutcomeUnknown = true
	return Apply(settings, next, false)
}

// CompleteCredential settles the exact pending key write: the fence is set, the
// generation is the one BeginCredential published, and the runtime is not
// itself unknown. A nil revision does not bind the document revision.
func CompleteCredential(settings Settings, tunnelID string, generation uint64, revision *uint64) (Delta, error) {
	if !settings.Connect.OutcomeUnknown || settings.Connector.Generation != generation ||
		revision != nil && settings.Revision != *revision || settings.Connector.runtimeUnknown() {
		return Delta{}, RefusedUnknown
	}
	connector := withdrawn(settings.Connector)
	connector.TunnelID = &tunnelID
	connector.Credential = CredentialStored
	return release(settings, connector)
}

// ReleaseCredential takes the fence back when the owner of the key knows the
// write never replaced it. It is bound to the exact document BeginCredential
// published and never releases a pending app check.
func ReleaseCredential(settings Settings, generation, revision uint64) (Delta, error) {
	if !settings.Connect.OutcomeUnknown || settings.Connector.AppPending() ||
		settings.Connector.Generation != generation || settings.Revision != revision ||
		settings.Connector.runtimeUnknown() {
		return Delta{}, RefusedUnknown
	}
	return release(settings, settings.Connector)
}

// release is the settlement that owns the credential fence. A pending app check
// still holds the flag.
func release(settings Settings, connector Connector) (Delta, error) {
	next := settings
	next.Revision++
	next.Connector = connector
	next.Connect = pendingReadiness(settings.Connect, connector, "")
	next.Connect.OutcomeUnknown = connector.AppPending()
	return Apply(settings, next, true)
}
