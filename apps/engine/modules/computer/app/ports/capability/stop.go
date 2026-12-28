package capability

import "context"

// StopConnectorBinding names the connector an original Stop closes.
type StopConnectorBinding struct {
	BuildID, BackendGeneration, RuntimeID, ConnectorGeneration string
}

// StopConnectorEvidence is the current Go endpoint owner. It retains the
// original successful Close operation+digest independently of any TS result.
// These reads never dispatch or retry a connector operation.
type StopConnectorEvidence interface {
	CurrentStopBinding(context.Context) (StopConnectorBinding, error)
	VerifyOriginalClose(context.Context, string, string, string, string, string) error
}
