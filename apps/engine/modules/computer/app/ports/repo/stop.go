package repo

import (
	"context"
)

// OriginalStopValidator is the read-only pre-effect check that a connector
// Close under an original C7 Stop parent names the exact connector that parent
// recorded.
type OriginalStopValidator interface {
	ValidateOriginalStopConnector(context.Context, ValidateOriginalStopConnectorParams) error
}

type ValidateOriginalStopConnectorParams struct {
	// ParentID is the ID of the original Stop; the rest names the connector.
	ParentID            string
	BuildID             string
	BackendGeneration   string
	RuntimeID           string
	ConnectorGeneration string
}

// StopRestriction reports whether a durable original Stop is pending, which
// refuses an ordinary connector Close. An error is a refusal too.
type StopRestriction interface {
	StopRestricted(context.Context) (bool, error)
}
