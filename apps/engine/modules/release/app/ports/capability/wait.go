package capability

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

// ProcessWaiter is the live handoff consumer's prepared process lifecycle port.
// Boot binds the original application service to one probe/start token. Neither
// a successful wait nor this interface grants closed custody or writer admission.
// Implementations retain the original absolute bound and trusted non-typed-nil
// dependency contract; the native handoff owner never constructs app policy.
type ProcessWaiter interface {
	ConfirmIdentity(context.Context, time.Time) error
	WaitExit(context.Context, time.Time) error
	// AwaitAbsence asks, until the bound and at least once, for the kernel's
	// "no such process" about the confirmed process. It reads no ps output, so
	// it still answers after a wait that ended unknown.
	AwaitAbsence(context.Context, time.Time) error
}

// UpdaterWaits is the process-wait owner of the live updater.
type UpdaterWaits interface {
	// New binds a waiter to one probe and start token.
	New(string, client.ProcessProbe, client.ProcessWaitClock) (ProcessWaiter, error)
	// Measure observes this very process through probe and joins it on every
	// path; a clean observation refusal is a launch_helper_identity refusal.
	Measure(ctx context.Context, until time.Time, pid int, probe client.UpdaterProbe, clock client.ProcessWaitClock) (release.HelperSelfIdentity, error)
}
