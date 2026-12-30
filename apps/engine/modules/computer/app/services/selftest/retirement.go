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
	o.SelfTest.stopAdmission(context.Background())
	return nil
}

// JoinSelfTest joins the self-test's custody.
func (o Retirement) JoinSelfTest() error {
	return o.SelfTest.joinCustody(context.Background())
}

// JoinCollectors joins the self-test's collectors.
func (o Retirement) JoinCollectors() error {
	_, err := o.SelfTest.JoinCollectors(context.Background(), JoinCollectorsCommand{})
	return err
}

// stopAdmission is what must happen before the stage owner is closed: stage
// admission closes and the run is cancelled, then the parent is signalled.
// Neither step can fail.
func (v *Service) stopAdmission(ctx context.Context) {
	_, _ = v.CloseStageAdmission(ctx, CloseStageAdmissionCommand{})
	_, _ = v.StopParent(ctx, StopParentCommand{})
}

// joinCustody is what must happen after the stage owner is closed: the stage
// is joined, then the parent, and only then the run's custody is closed.
// Neither join can fail; the error joins the closes' errors.
func (v *Service) joinCustody(ctx context.Context) error {
	_, _ = v.WaitStage(ctx, WaitStageCommand{})
	_, _ = v.WaitParent(ctx, WaitParentCommand{})
	_, err := v.CloseCustody(ctx, CloseCustodyCommand{})
	return err
}
