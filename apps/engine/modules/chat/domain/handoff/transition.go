package handoff

import (
	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

// Validate checks stored evidence without establishing live provenance.
func (r Record) Validate() error {
	if r.Version != 1 || r.Origin != LiveOwner {
		return domain.ErrHandoffInvalid
	}
	if err := validReceipt(r.Publication, r.Receipt); err != nil {
		return err
	}
	switch r.Stage {
	case Captured:
		if r.ACK != nil || r.Terminal != nil || r.Consumption != nil {
			return domain.ErrHandoffInvalid
		}
		return nil
	case Acknowledged, Terminated, Consumed:
	default:
		return domain.ErrHandoffInvalid
	}
	if r.ACK == nil || r.ACK.Publication != r.Publication {
		return domain.ErrHandoffInvalid
	}
	if r.Stage == Acknowledged {
		if r.Terminal != nil || r.Consumption != nil {
			return domain.ErrHandoffInvalid
		}
		return nil
	}
	if r.Terminal == nil {
		return domain.ErrHandoffInvalid
	}
	t := r.Terminal
	if t.Publication != r.Publication || t.Kind != NormalExit || t.StopMode != GracefulStop || t.ExitCode == nil || *t.ExitCode != 0 || t.Signal != "" {
		return domain.ErrHandoffRefused
	}
	if t.KnownACKDigest == ([32]byte{}) {
		return domain.ErrHandoffRefused
	}
	if r.Stage == Terminated {
		if r.Consumption != nil {
			return domain.ErrHandoffInvalid
		}
		return nil
	}
	if r.Consumption == nil || !r.Consumption.PreviousHostDrainConfirmed || r.Consumption.Next.ProfileID != r.Publication.Binding.ProfileID || !opaque.Valid(r.Consumption.Next.BackendGeneration) || r.Consumption.Next.BackendGeneration == r.Publication.Binding.BackendGeneration || !opaque.Valid(r.Consumption.AttemptID) {
		return domain.ErrHandoffRefused
	}
	c, b := r.Consumption, r.Publication.Binding
	n := c.NextBinding
	if !n.Valid() || n.ProfileID != c.Next.ProfileID || n.BackendGeneration != c.Next.BackendGeneration || n.ParentRoot != b.ParentRoot || n.ChatRoot != b.ChatRoot || n.HostLifetimeID == b.HostLifetimeID || n.ChildLaunchID == b.ChildLaunchID {
		return domain.ErrHandoffRefused
	}
	// v1's explicit empty receipt is build-independent. Consume and the store
	// also require the complete retained prefix to be empty; this record alone
	// cannot establish that. Nonempty compatibility remains same-build only.
	if n.BuildID != b.BuildID && len(r.Receipt.Write.Turns) != 0 {
		return domain.ErrHandoffRefused
	}
	return nil
}

// ValidateTransition checks adjacency. Storage also checks the entire prefix for reuse.
func (r Record) ValidateTransition(previous *Record, digest [32]byte) error {
	next := r
	if err := next.Validate(); err != nil {
		return err
	}
	if previous == nil {
		if next.Stage != Captured {
			return domain.ErrHandoffRefused
		}
		return nil
	}
	p := *previous
	if err := p.Validate(); err != nil {
		return err
	}
	return p.allows(next, digest)
}

func (p Record) allows(next Record, digest [32]byte) error {
	if p.Stage == Consumed {
		b, n := p.Publication.Binding, next.Publication.Binding
		if next.Stage != Captured || n.ProfileID != b.ProfileID || n.ParentRoot != b.ParentRoot || n.ChatRoot != b.ChatRoot || n != p.Consumption.NextBinding || n.HostLifetimeID == b.HostLifetimeID || n.ChildLaunchID == b.ChildLaunchID || next.Publication.HandoffID == p.Publication.HandoffID {
			return domain.ErrHandoffRefused
		}
		return nil
	}
	if p.Publication != next.Publication || p.Origin != next.Origin || !journal.SameRetirement(p.Receipt.Write, next.Receipt.Write) || p.Receipt.PublicationDigest != next.Receipt.PublicationDigest {
		return domain.ErrHandoffRefused
	}
	switch p.Stage {
	case Captured:
		if next.Stage != Acknowledged {
			return domain.ErrHandoffRefused
		}
	case Acknowledged:
		if next.Stage != Terminated || *p.ACK != *next.ACK || next.Terminal.KnownACKDigest != digest {
			return domain.ErrHandoffRefused
		}
	case Terminated:
		if next.Stage != Consumed || *p.ACK != *next.ACK || !sameTerminal(p.Terminal, next.Terminal) {
			return domain.ErrHandoffRefused
		}
	default:
		return domain.ErrHandoffRefused
	}
	return nil
}

// Acknowledge prepares a candidate for validation before publication.
func (h Head) Acknowledge(a ACK) (Record, error) {
	if h.Record == nil || h.Record.Stage != Captured || h.Record.Publication != a.Publication {
		return Record{}, domain.ErrHandoffRefused
	}
	r := CopyRecord(*h.Record)
	r.Stage = Acknowledged
	r.ACK = &a
	return r, nil
}

// ObserveTerminal prepares a candidate for validation before publication.
func (h Head) ObserveTerminal(t Terminal) (Record, error) {
	if h.Record == nil || h.Record.Stage != Acknowledged || h.Record.Publication != t.Publication || t.KnownACKDigest != h.Digest {
		return Record{}, domain.ErrHandoffRefused
	}
	r := CopyRecord(*h.Record)
	r.Stage = Terminated
	r.Terminal = &t
	r = CopyRecord(r)
	return r, nil
}

// Consume prepares a candidate for validation before publication.
func (h Head) Consume(p Publication, c Consumption) (Record, error) {
	if h.Record == nil || h.Record.Stage != Terminated || h.Record.Publication != p {
		return Record{}, domain.ErrHandoffRefused
	}
	// A known incompatible ancestor must refuse before Publish: an attempted
	// publication's failed reply is uncertainty, not a compatibility decision.
	if c.NextBinding.BuildID != p.Binding.BuildID && !h.EmptyRetirementChain {
		return Record{}, domain.ErrHandoffRefused
	}
	r := CopyRecord(*h.Record)
	r.Stage = Consumed
	r.Consumption = &c
	return r, nil
}
