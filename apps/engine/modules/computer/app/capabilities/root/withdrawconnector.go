package root

import (
	"context"
)

// WithdrawConnector revokes one durable participant.
func (c *Capability[M]) WithdrawConnector(ctx context.Context, participantID string) error {
	return c.d.Journal.ConnectorJournal().WithdrawConnector(ctx, participantID)
}
