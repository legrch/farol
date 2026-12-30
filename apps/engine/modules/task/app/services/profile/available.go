package profile

import (
	"context"
)

type AvailableQuery struct{}

type AvailableResult struct{}

// Available lets a surface refuse a closed lifetime.
func (s *Service) Available(ctx context.Context, _ AvailableQuery) (*AvailableResult, error) {
	if err := s.available(ctx); err != nil {
		return nil, err
	}
	return &AvailableResult{}, nil
}
