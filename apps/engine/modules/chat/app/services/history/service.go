// Package history reads the answers that earlier backend generations left: the
// completed retained results of the consumed handoff chain. It creates no live
// handle and grants no Send, Follow, resume or acknowledgement.
package history

import (
	"context"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

// Deps are what one start reads its earlier answers from.
type Deps struct {
	// Scope is the backend of a start without a predecessor; NewEmpty reads it,
	// New takes the origin's own.
	Scope     journal.Scope
	Authority capabilityport.HistoryReadAuthority
	// Origin is the consumed predecessor.
	Origin           capabilityport.HandoffHistory
	Results          repoport.DurableResults
	ResultBytesLimit int
}

// Service reads the answers that earlier generations left.
type Service struct {
	scope journal.Scope
	deps  Deps
}

// New returns the reader of a consumed predecessor. An absent origin is
// refused, never read as the empty history.
func New(deps Deps) (*Service, error) {
	if deps.Origin == nil || deps.Origin.Anchor().HeadDigest == ([32]byte{}) || deps.Authority == nil || deps.Results == nil || deps.ResultBytesLimit < 1 || deps.ResultBytesLimit > journal.MaxResultRecordBytes {
		return nil, domain.ErrHandoffInvalid
	}
	return &Service{
		scope: deps.Origin.Scope(),
		deps:  deps,
	}, nil
}

// NewEmpty is only for trusted known-first provisioning. It cannot inspect
// storage or be upgraded to a successor reader. An open failure must never fall
// back to this constructor. Current-lifetime answers remain live conversation
// results; this catalogue contains consumed ancestors only.
func NewEmpty(deps Deps) (*Service, error) {
	scope := deps.Scope
	if !opaque.Valid(scope.ProfileID) || !opaque.Valid(scope.BackendGeneration) || deps.Authority == nil {
		return nil, domain.ErrHandoffInvalid
	}
	return &Service{
		scope: scope,
		deps:  Deps{Authority: deps.Authority},
	}, nil
}

func (r *Service) admit(ctx context.Context) (capabilityport.HistoryReadLease, capabilityport.HistoryReadScope, error) {
	if r == nil || ctx == nil || ctx.Err() != nil {
		return nil, capabilityport.HistoryReadScope{}, domain.ErrHandoffInvalid
	}
	lease, err := r.deps.Authority.AdmitHistoryRead(ctx)
	if err != nil {
		return nil, capabilityport.HistoryReadScope{}, err
	}
	scope, err := historyScope(ctx, lease)
	if err != nil || scope.ProfileID != r.scope.ProfileID || scope.BackendGeneration != r.scope.BackendGeneration {
		return nil, capabilityport.HistoryReadScope{}, domain.ErrHandoffRefused
	}
	return lease, scope, nil
}

func historyScope(ctx context.Context, lease capabilityport.HistoryReadLease) (capabilityport.HistoryReadScope, error) {
	var scope capabilityport.HistoryReadScope
	if ctx == nil || lease == nil {
		return scope, domain.ErrHandoffInvalid
	}
	calls := 0
	err := lease.WithCurrent(ctx, func(current capabilityport.HistoryReadScope) error {
		calls++
		if calls != 1 || !opaque.Valid(current.ProfileID) || !opaque.Valid(current.BackendGeneration) || !opaque.Valid(current.OwnerID) {
			return domain.ErrHandoffRefused
		}
		scope = current
		return nil
	})
	if err != nil || calls != 1 || ctx.Err() != nil {
		return capabilityport.HistoryReadScope{}, domain.ErrHandoffRefused
	}
	return scope, nil
}

func (r *Service) current(ctx context.Context, lease capabilityport.HistoryReadLease, expected capabilityport.HistoryReadScope) error {
	if r.deps.Origin == nil {
		now, err := historyScope(ctx, lease)
		if err != nil || now != expected {
			return domain.ErrHandoffRefused
		}
		return nil
	}
	return r.deps.Origin.WithCurrent(ctx, func() error { return r.currentLocked(ctx, lease, expected) }, nil)
}

// Check after any wait for the handoff gate. Lock order is handoff then reader;
// authority callbacks only copy scope and must not reenter either owner. No IO
// occurs under the reader's callback, and a gate wait never renews a stale lease.
func (r *Service) currentLocked(ctx context.Context, lease capabilityport.HistoryReadLease, expected capabilityport.HistoryReadScope) error {
	now, err := historyScope(ctx, lease)
	if err != nil || now != expected {
		return domain.ErrHandoffRefused
	}
	return nil
}

func (r *Service) match(v repoport.HistoryMatch, scope capabilityport.HistoryReadScope) bool {
	b := v.Origin.Binding
	current := r.deps.Origin.Anchor().Consumption.NextBinding
	return v.Anchor == r.deps.Origin.Anchor() && b.Valid() && opaque.Valid(v.Origin.HandoffID) && v.Origin.ReceiptDigest != ([32]byte{}) &&
		b.ProfileID == scope.ProfileID && b.BackendGeneration != scope.BackendGeneration && b.BuildID == current.BuildID && b.ParentRoot == current.ParentRoot && b.ChatRoot == current.ChatRoot &&
		v.Turn.Binding.OwnerID == scope.OwnerID && handoff.CompletedRetained(v.Turn, journal.Scope{
		ProfileID:         b.ProfileID,
		BackendGeneration: b.BackendGeneration,
	}, b.ChatRoot, v.PreviousRevision)
}
