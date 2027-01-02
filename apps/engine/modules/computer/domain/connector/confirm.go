package connector

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Confirmation records that ChatGPT reached Farol over this tunnel with this
// key. It grants nothing: every call is authorised on its own.
type Confirmation struct {
	TunnelID            string `json:"tunnelId"`
	ConnectorGeneration uint64 `json:"connectorGeneration"`
	ConfirmedAt         string `json:"confirmedAt"`
}

// Confirmed reports a confirmation of the tunnel and the connector generation
// as they are now. No restart, folder or build ends one.
func (c Connector) Confirmed() bool {
	held := c.Confirmation
	return held != nil && c.TunnelID != nil && document.MatchesConfirmation(*c.TunnelID, c.Generation, held.TunnelID, held.ConnectorGeneration)
}

// Confirm saves that ChatGPT called Farol. One that stands is not written
// again.
func Confirm(settings Settings, now string) (Delta, error) {
	connector := settings.Connector
	if connector.TunnelID == nil {
		return Delta{}, domain.ErrConnectorInput
	}
	if connector.Confirmed() {
		return Delta{}, nil
	}
	next := settings
	next.Revision++
	next.Connector.Confirmation = &Confirmation{
		TunnelID:            *connector.TunnelID,
		ConnectorGeneration: connector.Generation,
		ConfirmedAt:         now,
	}
	if connector.Runtime != nil && connector.Runtime.State == RuntimeReady && !settings.Connect.OutcomeUnknown {
		next.Connect.NeedsAction = nil
	}
	return Apply(settings, next, false)
}

// carried moves a confirmation that stood before into the new generation of a
// change that keeps the tunnel and the key, such as one of the folders or of the
// tunnel client.
func carried(before, after Connector) Connector {
	after.Confirmation = nil
	if before.Confirmed() {
		moved := *before.Confirmation
		moved.ConnectorGeneration = after.Generation
		after.Confirmation = &moved
	}
	return after
}
