package registry

import "context"

type SealContextsCommand struct{}

type SealContextsResult struct{}

// SealContexts takes no further recovery or removal, ends the waits of those
// under way and joins them. It is safe to repeat.
func (s *Service) SealContexts(ctx context.Context, _ SealContextsCommand) (*SealContextsResult, error) {
	if s == nil {
		return &SealContextsResult{}, nil
	}
	if err := s.contexts.seal(ctx); err != nil {
		return nil, err
	}
	return &SealContextsResult{}, nil
}
