package launch

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/profile"
	nativeprofile "github.com/legrch/farol/pkg/profile"
)

func TestRefusalCodes(t *testing.T) {
	for reason, code := range map[error]string{
		domain.ErrSettingsUnsafe:    "SETTINGS_UNSAFE",
		domain.ErrSettingsCorrupt:   "SETTINGS_CORRUPT",
		domain.ErrSettingsTooLarge:  "SETTINGS_CORRUPT",
		domain.ErrSettingsRename:    "CONFIG_RENAME_REQUIRED",
		errors.New("/private/path"): "SETTINGS_READ_FAILED",
	} {
		if got := refusalCode(profile.DocumentFailure(reason)); got != code {
			t.Fatal(got)
		}
	}
	// The service's own values keep the codes of the profile kit's failures.
	for reason, code := range map[error]nativeprofile.Code{
		domain.ErrProfileBinding: nativeprofile.Invalid,
		domain.ErrProfileStorage: nativeprofile.Storage,
	} {
		if got := refusalCode(reason); got != string(code) || reason.Error() != string(code) {
			t.Error(reason, got)
		}
	}
	for _, settled := range []error{nativeprofile.Fail(nativeprofile.Storage), domain.ErrSettingsUnsafe, domain.ErrProfileComputer} {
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
