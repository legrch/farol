package lifecycle

import (
	"context"
	"strconv"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	app "github.com/legrch/farol/modules/computer/app/services/lifecycle"
)

// Owner is the launch root's owner as a start of the connector and a change of
// the authority ask it, inside this process. It keeps nothing: every proof is
// asked of the owner under the revision its asker carries.
type Owner struct{ Custody Custody }

var (
	_ capability.StartLifecycle     = Owner{}
	_ capability.ExecutionLifecycle = Owner{}
	_ capability.OwnerStopMarks     = Owner{}
)

func revisionOf(r app.Revision) capability.StartRevision {
	return capability.StartRevision{Lifetime: r.Lifetime, Stop: r.Stop}
}

func ownerRevision(r capability.StartRevision) app.Revision {
	return app.Revision{Lifetime: r.Lifetime, Stop: r.Stop}
}

// Revision is the current one.
func (o Owner) Revision(ctx context.Context) (capability.StartRevision, error) {
	proven, err := o.Custody.Proof(ctx, app.ProofQuery{})
	if err != nil {
		return capability.StartRevision{}, err
	}
	return revisionOf(proven.Revision), nil
}

// Prepare admits the launch contract of that digest.
func (o Owner) Prepare(ctx context.Context, digest string, seen capability.StartRevision) error {
	_, err := o.Custody.Prepare(ctx, app.PrepareCommand{Digest: digest, Seen: ownerRevision(seen)})
	return err
}

// HasUnconfirmedStop reports a standing Stop that nobody confirmed.
func (o Owner) HasUnconfirmedStop(ctx context.Context) (bool, error) {
	now, err := o.Custody.Observe(ctx, app.ObserveQuery{})
	if err != nil {
		return false, err
	}
	return now.Unconfirmed, nil
}

// MarkOwnerStop records the owner's Stop until its answer is saved.
func (o Owner) MarkOwnerStop(ctx context.Context) error {
	_, err := o.Custody.MarkOwnerStop(ctx, app.MarkOwnerStopCommand{})
	return err
}

// ClearOwnerStop removes that record.
func (o Owner) ClearOwnerStop(ctx context.Context) error {
	_, err := o.Custody.ClearOwnerStop(ctx, app.ClearOwnerStopCommand{})
	return err
}

// OwnerStopStands reports a Stop of the owner without its saved answer.
func (o Owner) OwnerStopStands(ctx context.Context) (bool, error) {
	now, err := o.Custody.OwnerStop(ctx, app.OwnerStopQuery{})
	if err != nil {
		return false, err
	}
	return now.Standing, nil
}

// BeginStop closes admission and answers the revision of this Stop.
func (o Owner) BeginStop(ctx context.Context) (capability.StartRevision, error) {
	stopped, err := o.Custody.Stop(ctx, app.StopCommand{})
	if err != nil {
		return capability.StartRevision{}, err
	}
	return revisionOf(stopped.Revision), nil
}

// WaitForStop answers once no member lives.
func (o Owner) WaitForStop(ctx context.Context) error {
	_, err := o.Custody.Wait(ctx, app.WaitCommand{})
	return err
}

// ConfirmStop records that the Stop of that revision is over.
func (o Owner) ConfirmStop(ctx context.Context, seen capability.StartRevision) error {
	_, err := o.Custody.Confirm(ctx, app.ConfirmCommand{Seen: ownerRevision(seen)})
	return err
}

// ConfirmedStop is the owner's proof where it is of that revision's Stop.
func (o Owner) ConfirmedStop(ctx context.Context, seen capability.StartRevision) (capability.ConfirmedStop, bool) {
	proven, err := o.Custody.Proof(ctx, app.ProofQuery{})
	if err != nil || proven.Proof == nil || proven.Proof.Lifetime != seen.Lifetime || proven.Proof.Stop != seen.Stop {
		return capability.ConfirmedStop{}, false
	}
	return capability.ConfirmedStop{LifecycleID: proven.Proof.Lifetime,
		StopRevision:        strconv.Itoa(proven.Proof.Stop),
		PreparationRevision: strconv.Itoa(proven.Proof.Preparation)}, true
}
