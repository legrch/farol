package handoff

import (
	"context"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

// RetirementDependencies are one backend's handoff owner and the parts of its
// lifetime.
type RetirementDependencies struct {
	Gate    domainowner.Gate
	Owner   *Service
	Binding domainhandoff.Binding
	// Freeze joins and freezes every owner of the lifetime in its order and
	// returns the clean retirement of the retiring one.
	Freeze func(context.Context) (repo.CleanRetirement, error)
	// Release joins the original reader; an unknown close forbids an ACK.
	Release func() error
}

// Retirement is the one retirement of a backend generation: at most one
// prepare, and the ACK of exactly what that prepare published. It publishes
// through the handoff owner and judges no journal or store state itself.
type Retirement struct {
	deps RetirementDependencies
	*retirementAttempt
}

// retirementAttempt is the one claim and its publication, read and written
// under the gate only. Every copy of a Retirement shares it, so a copy is never
// a second attempt; composition builds the original once.
type retirementAttempt struct {
	attempted   bool
	publication *domainhandoff.Publication
}

func NewRetirement(deps RetirementDependencies) *Retirement {
	return &Retirement{deps: deps, retirementAttempt: &retirementAttempt{}}
}

type PrepareCommand struct{ HandoffID string }

type PrepareResult struct{ Publication domainhandoff.Publication }

// Prepare claims the one attempt before the first freeze step, so no failure
// makes it available again.
func (r *Retirement) Prepare(ctx context.Context, cmd PrepareCommand) (*PrepareResult, error) {
	d := r.deps
	d.Gate.Lock()
	defer d.Gate.Unlock()
	if r.attempted {
		return nil, Refused
	}
	// Capture's own rule, asked before the claim: a handoff it can never
	// publish must not cost the one attempt.
	if !opaque.Valid(cmd.HandoffID) {
		return nil, Invalid
	}
	r.attempted = true
	origin, err := d.Freeze(ctx)
	if err != nil {
		return nil, err
	}
	captured, err := d.Owner.Capture(ctx, CaptureCommand{Binding: d.Binding, HandoffID: cmd.HandoffID, Origin: origin})
	if err != nil {
		return nil, err
	}
	r.publication = &captured.Publication
	return &PrepareResult{Publication: captured.Publication}, nil
}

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
