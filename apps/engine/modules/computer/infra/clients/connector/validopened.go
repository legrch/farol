package connector

import "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

// ValidOpened reports whether the opened report passes the wire schema.
func (Codec) ValidOpened(opened connector.Opened) bool {
	return shaped("ComputerConnectorOpened", OpenedToWire(opened))
}
