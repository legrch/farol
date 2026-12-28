package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Retirement is the self-test as the retirement of the ledger asks it.
type Retirement struct{ SelfTest *Service }

var _ capability.SelfTestParent = Retirement{}

// CloseParent implements capability.SelfTestParent.
func (r Retirement) CloseParent(ctx context.Context) (idle bool, err error) {
	stopped, err := r.SelfTest.FreezeParent(ctx, FreezeParentCommand{})
	return err == nil && !stopped.Busy, err
}
