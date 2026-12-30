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

// StopSelfTest, JoinSelfTest and JoinCollectors are this owner's steps of the
// runtime close: before the stage owner closes, after it, and after the
// connector has shut down.
func (o Retirement) StopSelfTest() error {
	_, err := o.SelfTest.StopAdmission(context.Background(), StopAdmissionCommand{})
	return err
}

// JoinSelfTest joins the self-test's custody.
func (o Retirement) JoinSelfTest() error {
	_, err := o.SelfTest.JoinCustody(context.Background(), JoinCustodyCommand{})
	return err
}

// JoinCollectors joins the self-test's collectors.
func (o Retirement) JoinCollectors() error {
	_, err := o.SelfTest.JoinCollectors(context.Background(), JoinCollectorsCommand{})
	return err
}
