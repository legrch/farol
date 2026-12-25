package recovery

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/profile"
)

func TestProfilesApplyThePackageRules(t *testing.T) {
	for _, p := range []recovery.RecoveryProfile{{}, {ProfileID: "p1", Root: "/private/tmp/x", Device: 1, Inode: 2}, {ProfileID: "p1", Root: "relative", Device: 1, Inode: 2}, {ProfileID: "p1", Root: "/private/tmp/x"}} {
		if got, want := (Profiles{}).Valid(p), profile.ValidBinding(profile.Binding(p)); got != want {
			t.Errorf("Valid(%+v) = %v, want %v", p, got, want)
		}
		if got, want := (Profiles{}).ValidPath(p.Root), profile.ValidPath(p.Root); got != want {
			t.Errorf("ValidPath(%q) = %v, want %v", p.Root, got, want)
		}
	}
}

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
