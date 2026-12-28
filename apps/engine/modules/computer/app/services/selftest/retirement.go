package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Retirement is the self-test as the retirement of the ledger asks it.
type Retirement struct{ SelfTest *Service }

var _ capability.SelfTestParent = Retirement{}

// CloseParent implements capability.SelfTestParent.
func (r Retirement) CloseParent(context.Context) (idle bool, err error) {
	return !r.SelfTest.freezeParent(), nil
}
