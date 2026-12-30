package handoff

import (
	"context"

	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

func (s *Service) publish(ctx context.Context, h *domainhandoff.Head, r domainhandoff.Record) (*domainhandoff.Head, error) {
	want, err := s.admit(h, r)
	if err != nil {
		return nil, err
	}
	got, err := s.store.Publish(ctx, h.Digest, domainhandoff.CopyRecord(r))
	return s.confirm(ctx, h, r, want, got, err)
}
