package retirement

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

// AcknowledgeRetirementCommand names the publication as the host received it: the digest
// is its lowercase hex.
type AcknowledgeRetirementCommand struct {
	HandoffID     string
	ReceiptDigest string
}

type AcknowledgeRetirementResult struct {
	Digest [32]byte
}

// AcknowledgeRetirement records the host's ACK of this lifetime's own publication only.
func (r *Service) AcknowledgeRetirement(ctx context.Context, cmd AcknowledgeRetirementCommand) (*AcknowledgeRetirementResult, error) {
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
	return &AcknowledgeRetirementResult{Digest: ack}, nil
}
