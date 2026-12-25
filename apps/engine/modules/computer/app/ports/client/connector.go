package client

// ConnectorGate serializes one connector owner. Trusted root supplies a distinct
// gate with synchronous, no-IO Lock/Unlock; never share it with Store or guard.
type ConnectorGate interface {
	Lock()
	Unlock()
}
