package handoff

import (
	"context"

	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

func (s *Service) load(ctx context.Context) (*domainhandoff.Head, error) {
	h, err := s.store.Load(ctx)
	if err != nil || ctx.Err() != nil || h == nil {
		s.markUnknown(ctx)
		return nil, Unknown
	}
	if h.Record == nil {
		if h.Digest != ([32]byte{}) || h.EmptyRetirementChain {
			s.markUnknown(ctx)
			return nil, Unknown
		}
		return &domainhandoff.Head{}, nil
	}
	d, e := s.store.Digest(domainhandoff.CopyRecord(*h.Record))
	if h.Record.Validate() != nil || e != nil || h.Digest == ([32]byte{}) || d != h.Digest || (h.EmptyRetirementChain && len(h.Record.Receipt.Write.Turns) != 0) {
		s.markUnknown(ctx)
		return nil, Unknown
	}
	r := domainhandoff.CopyRecord(*h.Record)
	return &domainhandoff.Head{Record: &r, Digest: h.Digest, EmptyRetirementChain: h.EmptyRetirementChain}, nil
}
