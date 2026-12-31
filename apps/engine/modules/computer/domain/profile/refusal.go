package profile

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// DocumentFailure is the refusal of a saved settings document that cannot be
// read.
func DocumentFailure(err error) error {
	switch {
	case errors.Is(err, domain.ErrSettingsCorrupt), errors.Is(err, domain.ErrSettingsTooLarge):
		return domain.ErrSettingsCorrupt
	case errors.Is(err, domain.ErrSettingsUnsafe):
		return domain.ErrSettingsUnsafe
	case errors.Is(err, domain.ErrSettingsRename):
		return domain.ErrSettingsRename
	}
	return domain.ErrProfileSettings
}
