package execution

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// The shell lease is admitted without the pre-admission step, and a nil issuer
// refuses a cancelled caller.
func TestAdmitShellLendsAShellLeaseWithoutAJoin(t *testing.T) {
	f := newFixture(t)
	f.issuer.BeforeAdmission = func(context.Context) error { return errors.New("joined") }
	got, err := f.issuer.AdmitShell(context.Background())
	if err != nil || got == nil || !got.Deadline().Equal(f.clock.Now().Add(authority.OrdinaryExecutionLifetime)) {
		t.Fatal(got, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err = (*Capability)(nil).AdmitShell(ctx)
	if got != nil {
		t.Fatal("cancelled caller admitted")
	}
	refused(t, err, "WORKSPACE_REQUEST_CANCELLED")
}
