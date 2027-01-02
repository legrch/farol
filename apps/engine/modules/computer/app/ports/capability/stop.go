package capability

import "context"

// StopConnectorBinding names the connector an original Stop closes.
type StopConnectorBinding struct {
	BuildID             string
	BackendGeneration   string
	RuntimeID           string
	ConnectorGeneration string
}

// StopConnectorEvidence is the current Go endpoint owner. It retains the
// original successful Close operation+digest independently of any TS result.
// These reads never dispatch or retry a connector operation.
type StopConnectorEvidence interface {
	CurrentStopBinding(context.Context) (StopConnectorBinding, error)
	VerifyOriginalClose(context.Context, OriginalClose) error
}
