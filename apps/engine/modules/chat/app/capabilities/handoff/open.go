package handoff

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

type OpenParams struct {
	Opening repoport.JournalOpening
	IDs     clientport.IDs
	Start   handoff.Start
}

// Open opens this backend's journal after checking the handoff head against the
// store mode. First provisioning needs a never-used handoff and answers with no
// origin. Every other start consumes exactly the recorded terminated handoff
// for a new generation. Each refusal precedes every write, and no failure is
// retried or answered by the other mode.
func (s *Capability) Open(ctx context.Context, params OpenParams) (*Origin, error) {
	head, err := s.store.LoadHandoff(ctx)
	if err != nil {
		return nil, err
	}
	switch params.Start.Mode {
	case handoff.StoreCreate:
		if head == nil || head.Record != nil {
			return nil, domain.ErrHandoffRefused
		}
		if err := params.Opening.CreateJournal(ctx); err != nil {
			return nil, err
		}
		return nil, nil
	case handoff.StoreOpen:
		return s.succeed(ctx, head, params.Opening, params.IDs, params.Start)
	}
	return nil, domain.ErrHandoffRefused
}

func (s *Capability) succeed(ctx context.Context, head *handoff.Head, opening repoport.JournalOpening, ids clientport.IDs, start handoff.Start) (*Origin, error) {
	if !start.PreviousHostDrainConfirmed || head == nil || head.Record == nil {
		return nil, domain.ErrHandoffRefused
	}
	attempt, err := ids.NewID()
	if err != nil {
		return nil, err
	}
	next := journal.Scope{
		ProfileID:         start.Binding.ProfileID,
		BackendGeneration: start.Binding.BackendGeneration,
	}
	proof, err := consume(ctx, s, head.Record.Publication, handoff.Consumption{
		PreviousHostDrainConfirmed: start.PreviousHostDrainConfirmed,
		Next:                       next,
		NextBinding:                start.Binding,
		AttemptID:                  attempt,
	})
	if err != nil {
		return nil, err
	}
	// consume fences this exact attempt before journal/open/handshake. Any later
	// error retains that fence; no constructor fallback or replacement generation.
	if err := proof.succeed(ctx, opening); err != nil {
		return nil, err
	}
	return proof.origin, nil
}

// successor holds one shared, single-use proof for the exact consumed scope.
// Copies must share the same spent flag, even when the journal constructor fails.
type successor struct {
	*retainedOrigin
	scope  journal.Scope
	origin *Origin
}

// succeed hands the journal the original proof and its paired scope.
// The journal consumes the proof under the handoff guard after publication.
func (s *successor) succeed(ctx context.Context, opening repoport.JournalOpening) error {
	return opening.SucceedJournal(ctx, repoport.SucceedJournalParams{
		Next:   s.scope,
		Origin: s.retainedOrigin,
	})
}

// consume durably claims the terminated publication for one successor.
func consume(ctx context.Context, s *Capability, p handoff.Publication, c handoff.Consumption) (*successor, error) {
	if s == nil || s.guard == nil {
		return nil, domain.ErrHandoffInvalid
	}
	s.guard.Lock()
	defer s.guard.Unlock()
	if err := s.check(ctx); err != nil {
		return nil, err
	}
	h, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	r, err := h.Consume(p, c)
	if err != nil {
		return nil, err
	}
	published, err := s.publish(ctx, h, r)
	if err != nil {
		return nil, err
	}
	return &successor{
		retainedOrigin: &retainedOrigin{
			receipt: handoff.CopyRecord(r).Receipt,
			guard:   s.guard,
		},
		scope: c.Next,
		origin: &Origin{
			owner: s,
			anchor: repoport.HistoryAnchor{
				HeadDigest:  published.Digest,
				Consumption: c,
			},
		},
	}, nil
}

type retainedOrigin struct {
	guard   owner.Gate
	receipt journal.RetirementReceipt
	used    bool
}

func (p *retainedOrigin) WithRetirement(ctx context.Context, inspect func(*journal.RetirementReceipt) error) error {
	if p == nil || ctx == nil || inspect == nil {
		return domain.ErrHandoffInvalid
	}
	p.guard.Lock()
	defer p.guard.Unlock()
	if p.used {
		return domain.ErrHandoffRefused
	}
	if ctx.Err() != nil {
		return domain.ErrHandoffCancelled
	}
	// Even a failed constructor/callback consumes this in-memory one-shot proof.
	p.used = true
	r := p.receipt
	r.Write = journal.CopyRetirement(r.Write)
	if err := inspect(&r); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return domain.ErrHandoffCancelled
	}
	return nil
}

var _ repoport.CleanRetirement = (*retainedOrigin)(nil)
