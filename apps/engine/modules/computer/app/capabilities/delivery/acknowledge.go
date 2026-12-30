package delivery

import (
	"context"
)

type AcknowledgeCommand struct {
	ReceiptID string
	Pending   Pending
}
type AcknowledgeResult struct{}

// Acknowledge accepts only the ID this lifetime gave the receipt of exactly this
// pending. It never initializes: a lifetime that offered nothing has no receipt.
func (d *Capability) Acknowledge(ctx context.Context, cmd AcknowledgeCommand) (*AcknowledgeResult, error) {
	d.dependencies.Gate.Lock()
	defer d.dependencies.Gate.Unlock()
	if d.frozen || d.owner == nil {
		return nil, errInvalid
	}
	receipt := d.receipts[cmd.ReceiptID]
	if receipt == nil || receipt.Binding() != cmd.Pending {
		return nil, errInvalid
	}
	if err := d.owner.ack(ctx, receipt); err != nil {
		return nil, err
	}
	return &AcknowledgeResult{}, nil
}
