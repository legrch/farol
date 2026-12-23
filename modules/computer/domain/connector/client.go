package connector

// SelectClient saves the tunnel client the owner chose. Choosing the saved one
// again changes nothing.
func SelectClient(settings Settings, client ClientSelection, now string) (Delta, error) {
	if settings.Uncertain() {
		return Delta{}, RefusedUnknown
	}
	connector := settings.Connector
	if connector.TunnelClient != nil && connector.TunnelClient.ClientSelection == client {
		return Delta{}, nil
	}
	connector.TunnelClient = &TunnelClient{ClientSelection: client, VerifiedAt: now}
	return reconfigure(settings, connector)
}

// SelectTunnel saves the tunnel ID. The saved ID again changes nothing.
func SelectTunnel(settings Settings, tunnelID string) (Delta, error) {
	if settings.Uncertain() {
		return Delta{}, RefusedUnknown
	}
	connector := settings.Connector
	if connector.TunnelID != nil && *connector.TunnelID == tunnelID {
		return Delta{}, nil
	}
	connector.TunnelID = &tunnelID
	return reconfigure(settings, connector)
}

// reconfigure publishes a changed connector: a new generation with no live
// record.
func reconfigure(settings Settings, connector Connector) (Delta, error) {
	next := settings
	next.Revision++
	next.Connector = withdrawn(connector)
	next.Connector.Generation++
	next.Connect = pendingReadiness(settings.Connect, next.Connector, "")
	return Apply(settings, next, false)
}
