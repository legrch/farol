package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Measurements is what was measured of the chosen Codex, for the owner of the
// tasks. It invents nothing in a launch without an owner of the settings.
type Measurements struct{ Settings *Capability }

// Last is the last measurement held, nil before the first.
func (m Measurements) Last() *settings.Controls {
	if m.Settings == nil {
		return nil
	}
	return m.Settings.Held(context.Background())
}
