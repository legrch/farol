package publication

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// readbackBound bounds the independent readback of one acknowledged renewal.
const readbackBound = 5 * time.Second

// Refusal is a refusal made before the call claimed or wrote anything, so its
// caller knows the request had no effect. It keeps the cause's text, identity
// and classification.
type Refusal struct{ Cause error }

func (r *Refusal) Error() string { return r.Cause.Error() }

// Unwrap exposes the cause.
func (r *Refusal) Unwrap() error { return r.Cause }

// Uncertain is a failure of an unknown root: whatever its cause says, an earlier
// or this call's own write has no confirmed outcome. Claimed reports that this
// call had claimed its own write: without it the call itself changed nothing.
type Uncertain struct {
	Cause   error
	Claimed bool
}

func (u *Uncertain) Error() string { return u.Cause.Error() }

// Unwrap exposes the cause.
func (u *Uncertain) Unwrap() error { return u.Cause }

// disclosed types the failure of one call. Every failure of an unknown root is
// Uncertain, and one that claimed and wrote nothing is a Refusal. A failure
// after the claim on a known root, and a cause that reports an unknown effect,
// keep their own classification. It takes R.
func (s *Service) disclosed(claimed bool, err error) error {
	if err == nil {
		return nil
	}
	s.state.Lock()
	defer s.state.Unlock()
	if s.unknown {
		return &Uncertain{Cause: err, Claimed: claimed}
	}
	if claimed || failure.Marked(err) {
		return err
	}
	return &Refusal{Cause: err}
}

// Renewing is the root with one renewal bound to a call. The renewal holds a
// live owner admission, so no command carries it.
type Renewing struct {
	s       *Service
	renewal *Renewal
}

// For binds renewal to s. A nil renewal names none.
func For(s *Service, renewal *Renewal) Renewing { return Renewing{s: s, renewal: renewal} }

// AttachRenewalCommand makes the bound renewal of one started slot the attached
// one. Attached runs under R after the swap, for the slot's own record of it.
type AttachRenewalCommand struct {
	Attached func()
}

// AttachRenewalResult reports the attachment.
type AttachRenewalResult struct{}

// AttachRenewal replaces the attached renewal with the bound one under R; a nil
// bound renewal detaches.
func (r Renewing) AttachRenewal(_ context.Context, cmd AttachRenewalCommand) (*AttachRenewalResult, error) {
	s := r.s
	s.state.Lock()
	defer s.state.Unlock()
	s.renewal = r.renewal
	if cmd.Attached != nil {
		cmd.Attached()
	}
	return &AttachRenewalResult{}, nil
}

// detachRenewal detaches one slot's renewal. attached reads the slot's record
// of it under R, and the attached renewal is cleared only when it is still the
// slot's own; a later slot's renewal stays attached.
func (s *Service) detachRenewal(attached func() *Renewal) error {
	if attached == nil {
		return s.unavailable()
	}
	s.state.Lock()
	defer s.state.Unlock()
	if s.renewal == attached() {
		s.renewal = nil
	}
	return nil
}

// RefreshCommand renews the record's approval once for the bound renewal of
// one connector slot, for the renewal attached when it starts if Attached is
// set, or for the owner's own publication when neither names one. A positive Bound
// ends the whole refresh after it, and marks it the proactive poll, whose wait
// for the effects and projection gates ends with it and with its caller.
type RefreshCommand struct {
	Attached bool
	Bound    time.Duration
}

// RefreshResult reports a refresh that published or found nothing to do.
// NotAttempted reports instead a poll that ended first: it claimed and wrote
// nothing, and a later poll may renew.
type RefreshResult struct{ NotAttempted bool }

// Refresh occurs only before the admission of a new operation, or in the
// bounded proactive poll. It never touches an issued lease, an old intent or
// a mutation. With no renewal bound, it refreshes the attached one if Attached
// is set, and else the owner's own publication.
func (s *Service) Refresh(ctx context.Context, cmd RefreshCommand) (*RefreshResult, error) {
	return s.refreshOnce(ctx, cmd, nil)
}

// Refresh is Service.Refresh for the bound renewal, which Attached overrides. A
// nil bound renewal refreshes the owner's own publication.
func (r Renewing) Refresh(ctx context.Context, cmd RefreshCommand) (*RefreshResult, error) {
	return r.s.refreshOnce(ctx, cmd, r.renewal)
}

// refreshOnce bounds the call first and reads the attached renewal after it.
func (s *Service) refreshOnce(ctx context.Context, cmd RefreshCommand, scope *Renewal) (*RefreshResult, error) {
	if cmd.Bound > 0 && ctx != nil {
		bounded, stop := s.bound(ctx, cmd.Bound)
		defer stop()
		ctx = bounded
	}
	if cmd.Attached {
		scope = s.attached()
	}
	out := &RefreshResult{}
	if err := s.refresh(ctx, scope, cmd.Bound > 0, out); err != nil {
		return nil, err
	}
	return out, nil
}

// attached reads the attached renewal under R.
func (s *Service) attached() *Renewal {
	s.state.Lock()
	defer s.state.Unlock()
	return s.renewal
}

// refresh is one renewal attempt. It joins the live host, the owner's
// publication and the sole Store; no request body can select it or supply
// renewable or current proof, and the original Settings receipt and the
// connector participant and launch stay immutable. Every error returned before
// the claim is a Refusal, and every error of an unknown root is Uncertain.
// A poll that ends after it started and before its claim, on a known root, is no
// failure: it marks out and returns no error, because an error ends the slot's
// renewal. A real refusal that coincides with that end is met again by the next
// poll. A poll that had ended before it started is refused.
func (s *Service) refresh(ctx context.Context, scope *Renewal, poll bool, out *RefreshResult) (err error) {
	claimed, started := false, false
	// Deferred first, so it runs after E and P are released.
	defer func() {
		err = s.disclosed(claimed, err)
		if _, refused := err.(*Refusal); refused && poll && started && ctx.Err() != nil {
			out.NotAttempted, err = true, nil
		}
	}()
	if ctx == nil || ctx.Err() != nil {
		return s.unavailable()
	}
	started = true
	if !s.enter(ctx, s.effects, poll) {
		return s.unavailable()
	}
	defer s.effects.Unlock()
	if s.retiring || ctx.Err() != nil {
		return s.unavailable()
	}
	if !s.enter(ctx, s.projection, poll) {
		return s.unavailable()
	}
	defer s.projection.Unlock()
	clock := s.clock()
	var observedAt time.Time
	var plan *authority.ApprovalRefreshPlan
	var publication *Known
	var revision uint64
	// Access -> connector owner -> host/activation -> root. The independent
	// standing-consent owner is this original acknowledged Settings
	// publication, explicitly selected by its private producer until
	// withdrawal. A fresh guarded read, not an expired Store snapshot,
	// establishes its currentness.
	err = s.store.WithOwnerApproval(ctx, func(status repo.ApprovalStatus, stored *authority.Approval) error {
		return s.withRenewalCurrent(ctx, scope, func() error {
			p := s.known
			// Known Store observation and current owner precede any claim or
			// write. Absence here is a refusal, unlike a missing post-commit
			// readback below.
			if stored == nil || !status.ApprovalPresent {
				return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
			}
			if status.Generation != p.Approval.Generation ||
				!authority.SameApprovalPolicy(*stored, p.Approval) || !stored.ExpiresAt.Equal(p.CurrentApproval().ExpiresAt) {
				return s.unavailable()
			}
			if !p.Renewable {
				return nil
			}
			now := clock.Now().Truncate(time.Millisecond)
			observedAt = now
			fence, err := strconv.ParseUint(p.Publication.Fence, 10, 64)
			if err != nil {
				return s.unavailable()
			}
			id := s.identity()
			b := authority.ApprovalRefreshBinding{ProfileID: id.ProfileID, BackendGeneration: id.BackendGeneration,
				PublicationOperationID: p.Publication.PublishOperationID, Fence: fence, StoreRevision: status.Revision,
				ComputerGeneration: p.Approval.Generation}
			planner := authority.PlanOwnerApprovalRefresh
			if scope != nil {
				b.ConnectorGeneration = scope.Host.ConnectorGeneration
				planner = authority.PlanApprovalRefresh
			}
			consent := p.Approval.Clone()
			consent.ExpiresAt = now.Add(authority.TaskGrantLifetime)
			w := authority.ApprovalRefreshWitness{Binding: b, Approval: consent, ObservedAt: now, Current: true, Renewable: true}
			plan, err = planner(p.Approval, *stored, b, w, now)
			publication, revision = p, status.Revision
			return err
		})
	})
	if err != nil || plan == nil || !plan.Publish {
		return err
	}
	// Qualify the original live participant independently. Store CAS protects
	// policy revocation; the final publication gate below also protects live
	// withdrawal, which does not itself change the Store revision.
	if scope != nil {
		err = s.store.WithSnapshot(ctx, scope.Seal.Participant.ParticipantID, func(snapshot port.AccessSnapshot) error {
			if snapshot.Participant == nil || snapshot.Approval == nil ||
				!authority.SameParticipantCeiling(*snapshot.Participant, scope.Seal.Participant) ||
				!authority.SameApprovalPolicy(*snapshot.Approval, scope.Seal.Approval) {
				return s.unavailable()
			}
			return s.withRenewalCurrent(ctx, scope, func() error { return nil })
		})
		if err != nil {
			return err
		}
	}
	if now := clock.Now(); now.Before(observedAt) || now.Sub(observedAt) > authority.ApprovalRefreshObservationAge {
		return s.unavailable()
	}
	operation, err := s.newID()
	if err != nil {
		return err
	}
	if err = s.claims.Claim(operation); err != nil {
		return err
	}
	claimed = true
	if err = s.store.UpdateApprovalWithPublication(ctx, revision, plan.Approval, func(publish func() error) error {
		return s.withRenewalCurrent(ctx, scope, func() error {
			if s.known != publication || !publication.Renewable {
				return s.unavailable()
			}
			if now := clock.Now(); now.Before(observedAt) || now.Sub(observedAt) > authority.ApprovalRefreshObservationAge {
				return s.unavailable()
			}
			return publish()
		})
	}); err != nil {
		// The Store's classified pre-write or CAS refusal is known. Disk
		// uncertainty or an unclassified result permanently fences the root,
		// without retry.
		var known *authority.Failure
		if s.store.OutcomeUnknown(err) || !errors.As(err, &known) {
			s.poison()
		}
		return err
	}
	// The Store acknowledged this one effect. Read it back independently of
	// caller and connector cancellation; withdrawal still denies all new work.
	readback, stop := s.bound(context.WithoutCancel(ctx), readbackBound)
	defer stop()
	err = s.store.WithOwnerApproval(readback, func(status repo.ApprovalStatus, current *authority.Approval) error {
		s.fence.Lock()
		defer s.fence.Unlock()
		s.state.Lock()
		defer s.state.Unlock()
		if readback.Err() != nil || s.known != publication || current == nil || !status.ApprovalPresent || status.Revision != revision+1 ||
			status.Generation != publication.Approval.Generation || publication.RefreshCount == ^uint64(0) ||
			!authority.SameApprovalPolicy(*current, plan.Approval) || !current.ExpiresAt.Equal(plan.Approval.ExpiresAt) {
			return s.unavailable()
		}
		copy := current.Clone()
		publication.Current = &copy
		publication.RefreshCount++
		return nil
	})
	if err != nil {
		s.poison()
		return err
	}
	// A known commit is not a positive activation receipt. Recheck currentness
	// separately, refusing a closed host without corrupting clean retirement.
	return s.withRenewalCurrent(ctx, scope, func() error { return nil })
}

// withRenewalCurrent runs inspect while one renewal, or the owner's own
// publication for a nil scope, is current. It runs under the Store gate for
// planning and participant qualification; the final post-commit liveness check
// needs no Store access and keeps the same order.
func (s *Service) withRenewalCurrent(ctx context.Context, scope *Renewal, inspect func() error) error {
	if scope != nil {
		return scope.Owner.WithCurrent(ctx, func(binding *authority.Binding) error {
			// The concrete host guard holds F and R here; never take them again.
			id := s.identity()
			if binding == nil || s.unknown || s.withdrawing || s.renewal != scope || s.known == nil ||
				s.known.Publication != scope.Publication || scope.Host.ProfileID != id.ProfileID ||
				scope.Host.BackendGeneration != id.BackendGeneration {
				return s.unavailable()
			}
			return inspect()
		})
	}
	s.fence.Lock()
	defer s.fence.Unlock()
	s.state.Lock()
	defer s.state.Unlock()
	p, id := s.known, s.identity()
	if ctx.Err() != nil || s.unknown || s.exhausted || s.withdrawing || p == nil ||
		strconv.FormatUint(s.revision, 10) != p.Publication.Fence ||
		p.Approval.OwnerID != id.OwnerID || p.Approval.ComputerID != id.ComputerID {
		return s.unavailable()
	}
	return inspect()
}
