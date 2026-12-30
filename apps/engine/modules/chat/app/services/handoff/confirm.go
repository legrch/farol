package handoff

import (
	"context"

	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

// confirm accepts a store reply only if it is exactly the admitted record at
// its digest; any other is unknown.
func (s *Service) confirm(ctx context.Context, h *domainhandoff.Head, r domainhandoff.Record, want [32]byte, got *domainhandoff.Head, err error) (*domainhandoff.Head, error) {
	if err != nil || ctx.Err() != nil || got == nil || got.Record == nil || got.Digest != want {
		s.markUnknown(ctx)
		return nil, Unknown
	}
	emptyChain := (h.Record == nil || h.EmptyRetirementChain) && len(r.Receipt.Write.Turns) == 0
	if got.Record.Validate() != nil || !domainhandoff.SameRecord(*got.Record, r) || got.EmptyRetirementChain != emptyChain {
		s.markUnknown(ctx)
		return nil, Unknown
	}
	copy := domainhandoff.CopyRecord(r)
	s.knownHead = got.Digest
	return &domainhandoff.Head{Record: &copy, Digest: got.Digest, EmptyRetirementChain: emptyChain}, nil
}
