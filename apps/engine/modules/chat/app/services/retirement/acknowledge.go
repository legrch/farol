package retirement

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

// AcknowledgeCommand names the publication as the host received it: the digest
// is its lowercase hex.
type AcknowledgeCommand struct {
	HandoffID     string
	ReceiptDigest string
}

type AcknowledgeResult struct {
	Digest [32]byte
}

// Acknowledge records the host's ACK of this lifetime's own publication only.
func (r *Service) Acknowledge(ctx context.Context, cmd AcknowledgeCommand) (*AcknowledgeResult, error) {
	d := r.deps
	d.Gate.Lock()
	defer d.Gate.Unlock()
	digest, err := handoff.Digest(cmd.ReceiptDigest)
	published := r.publication
	if err != nil || published == nil || published.HandoffID != cmd.HandoffID || published.ReceiptDigest != digest {
		return nil, domain.ErrHandoffRefused
	}
	// Missing/unknown cleanup never becomes an ACK, including when a late
	// original process supplies exit proof after the first deadline.
	if err := d.Drain.Handoff(); err != nil {
		return nil, err
	}
	ack, err := d.Owner.Acknowledge(ctx, handoff.ACK{Publication: *published})
	if err != nil {
		return nil, err
	}
	return &AcknowledgeResult{Digest: ack}, nil
}
