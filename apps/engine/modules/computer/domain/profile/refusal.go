package profile

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// The refusals of opening the profile of a launch, each by its code as its text.
var (
	ComputerMismatch = errors.New("SETTINGS_COMPUTER_MISMATCH")
	SettingsUnread   = errors.New("SETTINGS_READ_FAILED")
	// Invalid is a launch that no profile can be bound for, Storage a state
	// directory that holds no usable one.
	Invalid = errors.New("PROFILE_BINDING_INVALID")
	Storage = errors.New("native_profile_storage_invalid")
)

// DocumentFailure is the refusal of a saved settings document that cannot be
// read.
func DocumentFailure(err error) error {
	switch {
	case errors.Is(err, settings.Corrupt), errors.Is(err, settings.TooLarge):
		return settings.Corrupt
	case errors.Is(err, settings.Unsafe):
		return settings.Unsafe
	case errors.Is(err, settings.RenameRequired):
		return settings.RenameRequired
	}
	return SettingsUnread
}
