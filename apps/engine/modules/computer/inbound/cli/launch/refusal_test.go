package launch

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/pkg/profile"
)

func TestRefusalCodes(t *testing.T) {
	for reason, code := range map[error]string{
		settings.Unsafe: "SETTINGS_UNSAFE", settings.Corrupt: "SETTINGS_CORRUPT", settings.TooLarge: "SETTINGS_CORRUPT",
		settings.RenameRequired: "CONFIG_RENAME_REQUIRED", errors.New("/private/path"): "SETTINGS_READ_FAILED",
	} {
		if got := refusalCode(documentFailure(reason)); got != code {
			t.Fatal(got)
		}
	}
	for _, reason := range []error{errors.New("private text"), profile.Fail("not_a_code")} {
		if refusalCode(reason) != "STARTUP_UNCONFIRMED" {
			t.Fatal("unclassified text crossed the pipe")
		}
	}
}
