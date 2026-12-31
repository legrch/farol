package launch

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/profile"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	nativeprofile "github.com/legrch/farol/pkg/profile"
)

func TestRefusalCodes(t *testing.T) {
	for reason, code := range map[error]string{
		settings.Unsafe: "SETTINGS_UNSAFE", settings.Corrupt: "SETTINGS_CORRUPT", settings.TooLarge: "SETTINGS_CORRUPT",
		settings.RenameRequired: "CONFIG_RENAME_REQUIRED", errors.New("/private/path"): "SETTINGS_READ_FAILED",
	} {
		if got := refusalCode(profile.DocumentFailure(reason)); got != code {
			t.Fatal(got)
		}
	}
	// The service's own values keep the codes of the profile kit's failures.
	for reason, code := range map[error]nativeprofile.Code{profile.Invalid: nativeprofile.Invalid, profile.Storage: nativeprofile.Storage} {
		if got := refusalCode(reason); got != string(code) || reason.Error() != string(code) {
			t.Error(reason, got)
		}
	}
	for _, settled := range []error{nativeprofile.Fail(nativeprofile.Storage), settings.Unsafe, profile.ComputerMismatch} {
		if code := refusalCode(errors.Join(settled, nativeprofile.Fail(nativeprofile.CleanupUnknown))); code != "PROFILE_CLEANUP_UNKNOWN" {
			t.Error(code)
		}
		if code := refusalCode(errors.Join(settled, Unconfirmed(errors.New("opening")))); code != "STARTUP_UNCONFIRMED" {
			t.Error(code)
		}
	}
	for _, reason := range []error{errors.New("private text"), nativeprofile.Fail("not_a_code")} {
		if refusalCode(reason) != "STARTUP_UNCONFIRMED" {
			t.Fatal("unclassified text crossed the pipe")
		}
	}
}
