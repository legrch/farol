package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// HeldQuery asks for the last measurement.
type HeldQuery struct{}

// HeldResult is that measurement, nil before the first.
type HeldResult struct{ Controls *settings.Controls }

// Held answers it also in a launch that publishes none.
func (s *Service) Held(context.Context, HeldQuery) (*HeldResult, error) {
	return &HeldResult{s.proven()}, nil
}
