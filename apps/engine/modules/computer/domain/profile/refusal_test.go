package profile

import (
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func TestDocumentFailure(t *testing.T) {
	for reason, want := range map[error]error{
		settings.Unsafe: settings.Unsafe, settings.Corrupt: settings.Corrupt, settings.TooLarge: settings.Corrupt,
		settings.RenameRequired: settings.RenameRequired, errors.New("/private/path"): SettingsUnread,
	} {
		if got := DocumentFailure(fmt.Errorf("read: %w", reason)); got != want {
			t.Error(reason, got)
		}
	}
}
