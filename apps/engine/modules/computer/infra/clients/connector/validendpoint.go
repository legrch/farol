package connector

import "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

// ValidEndpoint reports whether the endpoint passes the wire schema.
func (Codec) ValidEndpoint(endpoint connector.Endpoint) bool {
	return shaped("ComputerConnectorEndpoint", endpointToWire(endpoint))
}
