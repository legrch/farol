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
	for _, settled := range []error{profile.Fail(profile.Storage), settings.Unsafe, errComputerMismatch} {
		if code := refusalCode(errors.Join(settled, profile.Fail(profile.CleanupUnknown))); code != "PROFILE_CLEANUP_UNKNOWN" {
			t.Error(code)
		}
		if code := refusalCode(errors.Join(settled, Unconfirmed(errors.New("opening")))); code != "STARTUP_UNCONFIRMED" {
			t.Error(code)
		}
	}
	for _, reason := range []error{errors.New("private text"), profile.Fail("not_a_code")} {
		if refusalCode(reason) != "STARTUP_UNCONFIRMED" {
			t.Fatal("unclassified text crossed the pipe")
		}
	}
}
