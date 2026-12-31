package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Held is the last measurement, nil before the first. It is answered also in a
// launch that publishes none.
func (s *Capability) Held(context.Context) *settings.Controls {
	return s.proven()
}
