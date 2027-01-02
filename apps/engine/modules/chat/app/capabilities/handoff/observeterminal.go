package handoff

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

// ObserveTerminal is the trusted host's observation of its exact child. It
// keeps the attempt open while the host confirms the reply. The host may need
// the capability's guard, so only store operations run under it.
func (s *Capability) ObserveTerminal(ctx context.Context, terminal handoff.Terminal, confirm func(context.Context) error) (err error) {
	p, err := s.prepare(ctx, terminal)
	if err != nil {
		return err
	}
	// A panic during confirmation must also give up the step.
	cleanup := context.WithoutCancel(ctx)
	defer func() {
		if p.step != nil {
			err = errors.Join(domain.ErrHandoffUnknown, err, p.abandon(cleanup))
		}
	}()
	if confirm == nil {
		return domain.ErrHandoffInvalid
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := confirm(ctx); err != nil || ctx.Err() != nil {
		return errors.Join(err, ctx.Err())
	}
	// A confirmed host reply commits even if the recorder times out afterwards.
	ctx = cleanup
	_, err = p.finalize(ctx)
	return err
}

func (s *Capability) prepare(ctx context.Context, t handoff.Terminal) (*preparation, error) {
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
	r, err := h.ObserveTerminal(t)
	if err != nil {
		return nil, err
	}
	want, err := s.admit(h, r)
	if err != nil {
		return nil, err
	}
	step, err := s.store.PrepareHandoff(ctx, repoport.HandoffParams{
		PriorDigest: h.Digest,
		Record:      handoff.CopyRecord(r),
	})
	if err != nil || ctx.Err() != nil || step == nil {
		s.markUnknown(ctx)
		if step != nil {
			_ = step.Abandon(context.WithoutCancel(ctx))
		}
		return nil, domain.ErrHandoffUnknown
	}
	return &preparation{
		service: s,
		step:    step,
		head:    h,
		record:  r,
		want:    want,
	}, nil
}

// preparation holds the store's provisional Terminated step to the same reply
// checks as every other publication.
type preparation struct {
	service *Capability
	step    repoport.HandoffPreparation
	head    *handoff.Head
	record  handoff.Record
	want    [32]byte
}

func (p *preparation) finalize(ctx context.Context) (*handoff.Head, error) {
	s := p.service
	s.guard.Lock()
	defer s.guard.Unlock()
	// A cancelled completion is not refused: the store and confirm judge it,
	// so it is unknown and fenced like any other failed reply.
	if s.uncertain {
		return nil, domain.ErrHandoffUnknown
	}
	// A failed completion already fences the store. Never settle it twice.
	step := p.step
	p.step = nil
	got, err := step.Finalize(ctx)
	return s.confirm(ctx, p.head, p.record, p.want, got, err)
}

func (p *preparation) abandon(ctx context.Context) error {
	p.service.guard.Lock()
	defer p.service.guard.Unlock()
	p.service.uncertain = true
	return p.step.Abandon(ctx)
}
