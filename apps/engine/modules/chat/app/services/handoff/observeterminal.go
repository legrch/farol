package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

// ObserveTerminal is intended for boot's root-qualified recorder mode of the
// same attested executable. It creates no runtime, Chat owner or provider.
// The Terminated stage it returns is provisional: the caller finalizes it only
// after the host confirmed the reply, and abandons it otherwise.
func (s *Service) ObserveTerminal(ctx context.Context, cmd ObserveTerminalCommand) (*ObserveTerminalResult, error) {
	t := cmd.Terminal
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
		return nil, Unknown
	}
	return &ObserveTerminalResult{Preparation: &preparation{service: s, step: step, head: h, record: r, want: want}}, nil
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

func (p *preparation) Finalize(ctx context.Context) (*domainhandoff.Head, error) {
	s := p.service
	s.guard.Lock()
	defer s.guard.Unlock()
	// A cancelled completion is not refused: the store and confirm judge it,
	// so it is unknown and fenced like any other failed reply.
	if s.uncertain {
		return nil, Unknown
	}
	got, err := p.step.Finalize(ctx)
	return s.confirm(ctx, p.head, p.record, p.want, got, err)
}

// Abandon fences the store through the step, and leaves this owner unknown.
func (p *preparation) Abandon(ctx context.Context) error {
	p.service.guard.Lock()
	defer p.service.guard.Unlock()
	p.service.uncertain = true
	return p.step.Abandon(ctx)
}
