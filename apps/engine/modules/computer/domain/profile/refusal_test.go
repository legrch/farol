package profile

import (
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func TestDocumentFailure(t *testing.T) {
	for reason, want := range map[error]error{
		domain.ErrSettingsUnsafe:    domain.ErrSettingsUnsafe,
		domain.ErrSettingsCorrupt:   domain.ErrSettingsCorrupt,
		domain.ErrSettingsTooLarge:  domain.ErrSettingsCorrupt,
		domain.ErrSettingsRename:    domain.ErrSettingsRename,
		errors.New("/private/path"): domain.ErrProfileSettings,
	} {
		if got := DocumentFailure(fmt.Errorf("read: %w", reason)); got != want {
			t.Error(reason, got)
		}
	}
}
