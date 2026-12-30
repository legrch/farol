package handoff

import (
	"context"

	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

// RetirementAcknowledgeCommand names the publication as the host received it:
// the digest is its lowercase hex.
type RetirementAcknowledgeCommand struct{ HandoffID, ReceiptDigest string }

type RetirementAcknowledgeResult struct{ Digest [32]byte }

// Acknowledge records the host's ACK of this lifetime's own publication only.
func (r *Retirement) Acknowledge(ctx context.Context, cmd RetirementAcknowledgeCommand) (*RetirementAcknowledgeResult, error) {
	d := r.deps
	d.Gate.Lock()
	defer d.Gate.Unlock()
	digest, err := domainhandoff.Digest(cmd.ReceiptDigest)
	published := r.publication
	if err != nil || published == nil || published.HandoffID != cmd.HandoffID || published.ReceiptDigest != digest {
		return nil, Refused
	}
	// Missing/unknown cleanup never becomes an ACK, including when a late
	// original process supplies exit proof after the first deadline.
	if err := d.Release(); err != nil {
		return nil, err
	}
	ack, err := d.Owner.Acknowledge(ctx, AcknowledgeCommand{ACK: domainhandoff.ACK{Publication: *published}})
	if err != nil {
		return nil, err
	}
	return &RetirementAcknowledgeResult{Digest: ack.Digest}, nil
}
