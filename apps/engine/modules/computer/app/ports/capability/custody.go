package capability

import "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

// ConnectorProcess is the connector process as a key change asks about it.
type ConnectorProcess interface {
	// State answers from memory.
	State() connector.Process
}
