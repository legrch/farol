package connector

// SelectApp saves the owner's ChatGPT app choice. Another name withdraws both
// attachments: the proof carries no app identity.
func SelectApp(settings Settings, selection AppSelection) (Delta, error) {
	connector := settings.Connector
	if settings.Connect.OutcomeUnknown || connector.runtimeUnknown() {
		return Delta{}, RefusedAppUnknown
	}
	if connector.TunnelID == nil || *connector.TunnelID != selection.TunnelID ||
		connector.Generation != selection.ConnectorGeneration {
		return Delta{}, RefusedAppChanged
	}
	next := settings
	next.Revision++
	next.Connector.ChatGPTApp = &selection
	if connector.ChatGPTApp == nil || connector.ChatGPTApp.Name != selection.Name {
		next.Connector.Attachment, next.Connector.LastVerifiedAttachment = nil, nil
		next.Connect = pendingReadiness(settings.Connect, connector, "Check the selected app in ChatGPT.")
	}
	return Apply(settings, next, false)
}
