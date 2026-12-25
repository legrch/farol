package connector

// A verified attachment is the only proof some older profiles hold. It is kept
// as the last verified one when a write clears the live field.

// Capture saves a still valid live attachment as the last verified one.
func Capture(settings Settings) (Delta, error) {
	attachment := capturable(settings)
	if attachment == nil {
		return Delta{}, nil
	}
	next := settings
	next.Revision++
	next.Connector.LastVerifiedAttachment = attachment
	return Apply(settings, next, false)
}

// Retain names what a write from before to after must also keep.
func Retain(before, after Settings) Delta { return diff(after, retain(before, after)) }

// capturable is the live attachment when every record it names still agrees,
// and no last verified proof exists yet.
func capturable(settings Settings) *Attachment {
	connector := settings.Connector
	attachment, runtime, verified := connector.Attachment, connector.Runtime, settings.Connect.Verified
	if connector.LastVerifiedAttachment != nil || attachment == nil ||
		runtime == nil || runtime.State != RuntimeReady ||
		connector.TunnelID == nil || *connector.TunnelID != attachment.TunnelID ||
		connector.Generation != attachment.ConnectorGeneration ||
		runtime.RuntimeGeneration != attachment.RuntimeGeneration ||
		runtime.BuildID != attachment.BuildID ||
		runtime.ComputerGeneration != attachment.ComputerGeneration ||
		settings.Computer.Generation != attachment.ComputerGeneration ||
		verified == nil || verified.ConfigRevision != attachment.ConnectorGeneration ||
		!same(verified.WorkspaceID, attachment.WorkspaceID) ||
		verified.RuntimeGeneration != attachment.RuntimeGeneration ||
		verified.BuildID != attachment.BuildID ||
		!settings.Computer.holds(attachment.WorkspaceID) {
		return nil
	}
	return attachment
}

// retain keeps the proof a write would destroy. Another app or tunnel is a real
// invalidation: the record carries no app identity.
func retain(before, after Settings) Settings {
	connector := after.Connector
	if connector.LastVerifiedAttachment != nil || connector.Attachment != nil {
		return after
	}
	prior := before.Connector
	if !same(prior.TunnelID, connector.TunnelID) || appName(prior) != appName(connector) {
		return after
	}
	attachment := capturable(before)
	if attachment == nil {
		return after
	}
	after.Connector.LastVerifiedAttachment = attachment
	return after
}

// appName is empty without a choice; a saved name never is.
func appName(connector Connector) string {
	if connector.ChatGPTApp == nil {
		return ""
	}
	return connector.ChatGPTApp.Name
}
