package connector

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// ReconnectQuery observes the retained admission; it admits nothing.
type ReconnectQuery struct{}

// ReconnectResult is an independent copy of the owner's task correlation.
type ReconnectResult struct{ Binding authority.Binding }

// Reconnect observes exact admission on this retained owner, never re-admission.
// It accepts no reconstructed IDs and returns an independent correlation value.
// Root retains the original issuer; this observation never constructs or renews
// one. Each operation still admits a fixed lease through current access/owner gates.
func (s *Service) Reconnect(ctx context.Context, _ ReconnectQuery) (*ReconnectResult, error) {
	var result *ReconnectResult
	err := s.withCurrent(ctx, func(b *authority.Binding) error {
		if b == nil {
			return failure()
		}
		result = &ReconnectResult{Binding: *b}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
