package handoff

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

// ObserveTerminalCommand is the trusted host's observation of its exact child.
type ObserveTerminalCommand struct{ Terminal domainhandoff.Terminal }

// ObserveTerminalResult carries the verified head after confirmation.
type ObserveTerminalResult struct{ Head domainhandoff.Head }

// ObserveTerminal keeps the attempt open while the host confirms the reply.
// The host may need the service guard, so only store operations run under it.
func (o observer) ObserveTerminal(ctx context.Context, cmd ObserveTerminalCommand) (result *ObserveTerminalResult, err error) {
	p, err := o.service.prepare(ctx, cmd.Terminal)
	if err != nil {
		return nil, err
	}
	// A panic during confirmation must also give up the step.
	cleanup := context.WithoutCancel(ctx)
	defer func() {
		if p.step != nil {
			err = errors.Join(Unknown, err, p.abandon(cleanup))
		}
	}()
	if o.confirm == nil {
		return nil, Invalid
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err := o.confirm(ctx); err != nil || ctx.Err() != nil {
		return nil, errors.Join(err, ctx.Err())
	}
	if o.host {
		ctx = cleanup
	}
	head, err := p.finalize(ctx)
	if err != nil {
		return nil, err
	}
	return &ObserveTerminalResult{Head: *head}, nil
}

// observerFor binds the host's confirmation to one terminal observation.
func observerFor(s *Service, confirm func(context.Context) error) observer {
	return observer{service: s, confirm: confirm}
}

type observer struct {
	service *Service
	confirm func(context.Context) error
	// A confirmed host reply commits even if the recorder times out afterwards.
	host bool
}

func (s *Service) prepare(ctx context.Context, t domainhandoff.Terminal) (*preparation, error) {
	if s == nil || s.guard == nil {
		return nil, Invalid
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
	step, err := s.store.Prepare(ctx, h.Digest, domainhandoff.CopyRecord(r))
	if err != nil || ctx.Err() != nil || step == nil {
		s.markUnknown(ctx)
		if step != nil {
			_ = step.Abandon(context.WithoutCancel(ctx))
		}
		return nil, Unknown
	}
	return &preparation{service: s, step: step, head: h, record: r, want: want}, nil
}

// preparation holds the store's provisional Terminated step to the same reply
// checks as every other publication.
type preparation struct {
	service *Service
	step    repo.HandoffPreparation
	head    *domainhandoff.Head
	record  domainhandoff.Record
	want    [32]byte
}

func (p *preparation) finalize(ctx context.Context) (*domainhandoff.Head, error) {
	s := p.service
	s.guard.Lock()
	defer s.guard.Unlock()
	// A cancelled completion is not refused: the store and confirm judge it,
	// so it is unknown and fenced like any other failed reply.
	if s.uncertain {
		return nil, Unknown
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
