package lifecycle

import (
	"context"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Launch is the launch root's owner as a start of the connector and a change of
// the authority ask it, inside this process. It keeps nothing: every proof is
// asked of the owner under the revision its asker carries.
type Launch struct{ Owner *Service }

var (
	_ capability.StartLifecycle     = Launch{}
	_ capability.ExecutionLifecycle = Launch{}
)

func revisionOf(r Revision) connector.StartRevision {
	return connector.StartRevision{Lifetime: r.Lifetime, Stop: r.Stop}
}

func ownerRevision(r connector.StartRevision) Revision {
	return Revision{Lifetime: r.Lifetime, Stop: r.Stop}
}

// Revision is the current one.
func (o Launch) Revision(ctx context.Context) (connector.StartRevision, error) {
	proven, err := o.Owner.Proof(ctx, ProofQuery{})
	if err != nil {
		return connector.StartRevision{}, err
	}
	return revisionOf(proven.Revision), nil
}

// Prepare admits the launch contract of that digest.
func (o Launch) Prepare(ctx context.Context, digest string, seen connector.StartRevision) error {
	_, err := o.Owner.Prepare(ctx, PrepareCommand{Digest: digest, Seen: ownerRevision(seen)})
	return err
}

// HasUnconfirmedStop reports a standing Stop that nobody confirmed.
func (o Launch) HasUnconfirmedStop(ctx context.Context) (bool, error) {
	now, err := o.Owner.Observe(ctx, ObserveQuery{})
	if err != nil {
		return false, err
	}
	return now.Unconfirmed, nil
}

// BeginStop closes admission and answers the revision of this Stop.
func (o Launch) BeginStop(ctx context.Context) (connector.StartRevision, error) {
	stopped, err := o.Owner.Stop(ctx, StopCommand{})
	if err != nil {
		return connector.StartRevision{}, err
	}
	return revisionOf(stopped.Revision), nil
}

// WaitForStop answers once no member lives.
func (o Launch) WaitForStop(ctx context.Context) error {
	_, err := o.Owner.Wait(ctx, WaitCommand{})
	return err
}

// ConfirmStop records that the Stop of that revision is over.
func (o Launch) ConfirmStop(ctx context.Context, seen connector.StartRevision) error {
	_, err := o.Owner.Confirm(ctx, ConfirmCommand{Seen: ownerRevision(seen)})
	return err
}

// ConfirmedStop is the owner's proof where it is of that revision's Stop.
func (o Launch) ConfirmedStop(ctx context.Context, seen connector.StartRevision) (capability.ConfirmedStop, bool) {
	proven, err := o.Owner.Proof(ctx, ProofQuery{})
	if err != nil || proven.Proof == nil || proven.Proof.Lifetime != seen.Lifetime || proven.Proof.Stop != seen.Stop {
		return capability.ConfirmedStop{}, false
	}
	return capability.ConfirmedStop{LifecycleID: proven.Proof.Lifetime,
		StopRevision:        strconv.Itoa(proven.Proof.Stop),
		PreparationRevision: strconv.Itoa(proven.Proof.Preparation)}, true
}
