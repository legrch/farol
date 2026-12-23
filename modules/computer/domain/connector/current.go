package connector

import "slices"

// Invalidate withdraws live records that no longer match the connector or the
// Computer generation. It does not move the revision: the write that carries it
// does.
func Invalidate(settings Settings) Delta { return diff(settings, invalidate(settings)) }

func invalidate(settings Settings) Settings {
	connector := settings.Connector
	runtime, challenge, attachment := connector.Runtime, connector.Challenge, connector.Attachment
	computer := settings.Computer.Generation
	runtimeCurrent := runtime == nil ||
		runtime.ConnectorGeneration == connector.Generation && runtime.ComputerGeneration == computer
	challengeCurrent := challenge == nil ||
		runtime != nil && runtime.State == RuntimeReady &&
			challenge.RuntimeGeneration == runtime.RuntimeGeneration &&
			challenge.ComputerGeneration == computer &&
			challenge.BuildID == runtime.BuildID
	attachmentCurrent := attachment == nil ||
		runtime != nil && runtime.State == RuntimeReady &&
			attachment.ConnectorGeneration == connector.Generation &&
			attachment.RuntimeGeneration == runtime.RuntimeGeneration &&
			attachment.ComputerGeneration == computer &&
			attachment.BuildID == runtime.BuildID &&
			connector.TunnelID != nil && attachment.TunnelID == *connector.TunnelID
	if runtimeCurrent && challengeCurrent && attachmentCurrent {
		return settings
	}
	next := settings
	next.Connector = withdrawn(connector)
	next.Connector.Generation++
	next.Connect = pendingReadiness(settings.Connect, next.Connector,
		"Restart the connector after changing Computer authority.")
	return next
}

// selects reports whether expected is the workspace a connection is for: nil
// only when no folder is configured, and otherwise the folder of the current
// Computer verification. Unverified folders select nothing, not even nil.
func (c Computer) selects(expected *string) bool {
	if len(c.Workspaces) == 0 {
		return expected == nil
	}
	verified := c.Verification
	return expected != nil && verified != nil && verified.ConfigRevision == c.Generation &&
		verified.WorkspaceID != nil && *verified.WorkspaceID == *expected &&
		slices.ContainsFunc(c.Workspaces, func(w Workspace) bool { return w.WorkspaceID == *expected })
}
