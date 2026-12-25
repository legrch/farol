package connector

// AdmitClient decides whether another tunnel client may take the place of the
// saved one, before SelectClient saves it: not over an unknown outcome of the
// key or the process, and not under a client that runs. A pending app check
// alone refuses nothing: it says nothing about either, and SelectClient keeps it.
func AdmitClient(settings Settings, running bool) error {
	switch {
	case settings.Uncertain():
		return RefusedUnknown
	case running:
		return RefusedStop
	}
	return nil
}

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

// EarlierClient is what the window says about an earlier client that an answer
// waited for.
type EarlierClient string

const (
	// EarlierClosing: Farol asks by itself whether it closed.
	EarlierClosing EarlierClient = "closing"
	// EarlierOpen: Farol asked for the last time and it had not.
	EarlierOpen EarlierClient = "open"
	// EarlierClosed: it closed, and the Stop that was owed is done.
	EarlierClosed EarlierClient = "closed"
)
