package publication

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
)

// refreshCommand renews the record's approval once for the bound renewal of
// one connector slot, for the renewal attached when it starts if Attached is
// set, or for the owner's own publication when neither names one. A positive Bound
// ends the whole refresh after it, and marks it the proactive poll, whose wait
// for the effects and projection gates ends with it and with its caller.
type refreshCommand struct {
	Attached bool
	Bound    time.Duration
}

// refreshResult reports a refresh that published or found nothing to do.
// NotAttempted reports instead a poll that ended first: it claimed and wrote
// nothing, and a later poll may renew.
type refreshResult struct{ NotAttempted bool }

// readbackBound bounds the independent readback of one acknowledged renewal.
const readbackBound = 5 * time.Second

// Refresh occurs only before the admission of a new operation, or in the
// bounded proactive poll. It never touches an issued lease, an old intent or
// a mutation. It refreshes the attached renewal, and without one the owner's own
// publication.
func (s *Capability) Refresh(ctx context.Context) error {
	_, err := s.refreshOnce(ctx, refreshCommand{Attached: true}, nil)
	return err
}

// refreshOnce bounds the call first and reads the attached renewal after it.
func (s *Capability) refreshOnce(ctx context.Context, cmd refreshCommand, scope *Renewal) (*refreshResult, error) {
	if cmd.Bound > 0 && ctx != nil {
		bounded, stop := s.bound(ctx, cmd.Bound)
		defer stop()
		ctx = bounded
	}
	if cmd.Attached {
		scope = s.attached()
	}
	out := &refreshResult{}
	if err := s.refresh(ctx, scope, cmd.Bound > 0, out); err != nil {
		return nil, err
	}
	return out, nil
}

// attached reads the attached renewal under R.
func (s *Capability) attached() *Renewal {
	s.state.Lock()
	defer s.state.Unlock()
	return s.renewal
}

// refresh is one renewal attempt. It joins the live host, the owner's
// publication and the sole Store; no request body can select it or supply
// renewable or current proof, and the original Settings receipt and the
// connector participant and launch stay immutable. Every error returned before
// the claim is a PublicationRefusal, and every error of an unknown root is
// PublicationUncertain.
// A poll that ends after it started and before its claim, on a known root, is no
// failure: it marks out and returns no error, because an error ends the slot's
// renewal. A real refusal that coincides with that end is met again by the next
// poll. A poll that had ended before it started is refused.
func (s *Capability) refresh(ctx context.Context, scope *Renewal, poll bool, out *refreshResult) (err error) {
	claimed, started := false, false
	// Deferred first, so it runs after E and P are released.
	defer func() {
		err = s.disclosed(claimed, err)
		if _, refused := err.(*domain.PublicationRefusal); refused && poll && started && ctx.Err() != nil {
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
	var record *publication.Known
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
				!authority.SameApprovalPolicy(*stored, p.Approval) || !stored.ExpiresAt.Equal(p.Expiry()) {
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
			record, revision = p, status.Revision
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
		err = s.store.WithSnapshot(ctx, scope.Seal.Participant.ParticipantID, func(snapshot authority.Snapshot) error {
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
	if err = s.claims(operation); err != nil {
		return err
	}
	claimed = true
	if err = s.store.UpdateApprovalWithPublication(ctx, repo.ApprovalParams{Revision: revision, Approval: plan.Approval}, func(publish func() error) error {
		return s.withRenewalCurrent(ctx, scope, func() error {
			if s.known != record || !record.Renewable {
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
		var known *domain.AuthorityFailure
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
		if readback.Err() != nil || s.known != record || current == nil || !status.ApprovalPresent || status.Revision != revision+1 ||
			status.Generation != record.Approval.Generation || record.RefreshCount == ^uint64(0) ||
			!authority.SameApprovalPolicy(*current, plan.Approval) || !current.ExpiresAt.Equal(plan.Approval.ExpiresAt) {
			return s.unavailable()
		}
		copy := current.Clone()
		record.Current = &copy
		record.RefreshCount++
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
