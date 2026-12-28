package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Measurements is what the desktop measured of its Codex, for the owner of the
// tasks. It invents nothing in a launch without an owner of the settings.
type Measurements struct{ Settings *Service }

// Last is the last measurement held, nil before the first.
func (m Measurements) Last() *settings.Controls {
	if m.Settings == nil {
		return nil
	}
	held, err := m.Settings.Held(context.Background(), HeldQuery{})
	if err != nil {
		return nil
	}
	return held.Controls
}
