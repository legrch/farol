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

// RestartedApp is the choice a ready restart carries into its new generation,
// nil when there is nothing to save. The choice only routes a check; the proof
// is never carried.
func RestartedApp(settings Settings) *AppSelection {
	connector := settings.Connector
	selected, runtime := connector.ChatGPTApp, connector.Runtime
	if selected == nil || connector.TunnelID == nil || selected.TunnelID != *connector.TunnelID ||
		// The generation it already has needs no write; a later one is not ours.
		selected.ConnectorGeneration >= connector.Generation ||
		connector.AppPending() || settings.Connect.OutcomeUnknown ||
		runtime == nil || runtime.State != RuntimeReady ||
		runtime.ConnectorGeneration != connector.Generation ||
		runtime.ComputerGeneration != settings.Computer.Generation {
		return nil
	}
	carried := *selected
	carried.ConnectorGeneration = connector.Generation
	return &carried
}
