package recovery

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/profile"
)

func TestProfilesQualifyReturnsTheFailureUnchanged(t *testing.T) {
	q, err := (Profiles{}).Qualify(recovery.RecoveryProfile{})
	var failure *profile.Failure
	if q != nil || !errors.As(err, &failure) || failure.Code != profile.Invalid {
		t.Fatalf("Qualify = %v, %v", q, err)
	}
	_, want := profile.Qualify(profile.Binding{})
	if err.Error() != want.Error() {
		t.Fatalf("error %q, want %q", err, want)
	}
}
