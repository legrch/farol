// Package handoff owns clean retirement of empty, never-dispatched or exactly
// retained completed registries. It creates no restored conversation handles.
// Trusted boot owns root/host qualification and exact successor construction.
package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

// Capability is the one owner of the handoff record of this start.
type Capability struct {
	guard     owner.Gate
	store     repoport.HandoffStore
	uncertain bool
	knownHead [32]byte
}

func New(store repoport.HandoffStore) (*Capability, error) {
	if store == nil {
		return nil, domain.ErrHandoffInvalid
	}
	guard := store.HandoffGuard()
	if guard == nil {
		return nil, domain.ErrHandoffInvalid
	}
	return &Capability{
		store: store,
		guard: guard,
	}, nil
}

func (s *Capability) check(ctx context.Context) error {
	if s == nil || s.store == nil || ctx == nil {
		return domain.ErrHandoffInvalid
	}
	if s.uncertain {
		return domain.ErrHandoffUnknown
	}
	if ctx.Err() != nil {
		return domain.ErrHandoffCancelled
	}
	return nil
}

func (s *Capability) load(ctx context.Context) (*handoff.Head, error) {
	h, err := s.store.LoadHandoff(ctx)
	if err != nil || ctx.Err() != nil || h == nil {
		s.markUnknown(ctx)
		return nil, domain.ErrHandoffUnknown
	}
	if h.Record == nil {
		if h.Digest != ([32]byte{}) || h.EmptyRetirementChain {
			s.markUnknown(ctx)
			return nil, domain.ErrHandoffUnknown
		}
		return &handoff.Head{}, nil
	}
	d, e := s.store.DigestHandoff(handoff.CopyRecord(*h.Record))
	if h.Record.Validate() != nil || e != nil || h.Digest == ([32]byte{}) || d != h.Digest || (h.EmptyRetirementChain && len(h.Record.Receipt.Write.Turns) != 0) {
		s.markUnknown(ctx)
		return nil, domain.ErrHandoffUnknown
	}
	r := handoff.CopyRecord(*h.Record)
	return &handoff.Head{
		Record:               &r,
		Digest:               h.Digest,
		EmptyRetirementChain: h.EmptyRetirementChain,
	}, nil
}

// admit judges the transition from h to r before any store IO and returns the
// digest the store's reply must carry.
func (s *Capability) admit(h *handoff.Head, r handoff.Record) ([32]byte, error) {
	if err := r.ValidateTransition(h.Record, h.Digest); err != nil {
		return [32]byte{}, err
	}
	want, e := s.store.DigestHandoff(handoff.CopyRecord(r))
	if e != nil || want == ([32]byte{}) {
		return [32]byte{}, domain.ErrHandoffInvalid
	}
	return want, nil
}

// confirm accepts a store reply only if it is exactly the admitted record at
// its digest; any other is unknown.
func (s *Capability) confirm(ctx context.Context, h *handoff.Head, r handoff.Record, want [32]byte, got *handoff.Head, err error) (*handoff.Head, error) {
	if err != nil || ctx.Err() != nil || got == nil || got.Record == nil || got.Digest != want {
		s.markUnknown(ctx)
		return nil, domain.ErrHandoffUnknown
	}
	emptyChain := (h.Record == nil || h.EmptyRetirementChain) && len(r.Receipt.Write.Turns) == 0
	if got.Record.Validate() != nil || !handoff.SameRecord(*got.Record, r) || got.EmptyRetirementChain != emptyChain {
		s.markUnknown(ctx)
		return nil, domain.ErrHandoffUnknown
	}
	copy := handoff.CopyRecord(r)
	s.knownHead = got.Digest
	return &handoff.Head{
		Record:               &copy,
		Digest:               got.Digest,
		EmptyRetirementChain: emptyChain,
	}, nil
}

func (s *Capability) publish(ctx context.Context, h *handoff.Head, r handoff.Record) (*handoff.Head, error) {
	want, err := s.admit(h, r)
	if err != nil {
		return nil, err
	}
	got, err := s.store.PublishHandoff(ctx, repoport.HandoffParams{
		PriorDigest: h.Digest,
		Record:      handoff.CopyRecord(r),
	})
	return s.confirm(ctx, h, r, want, got, err)
}

func (s *Capability) markUnknown(ctx context.Context) {
	if !s.uncertain {
		s.uncertain = true
		// Cancellation after possible publication cannot suppress its uncertainty
		// fence. This is a distinct one-shot fence, never a publication retry.
		_ = s.store.FenceHandoffs(context.WithoutCancel(ctx))
	}
}

var (
	_ capabilityport.HandoffRecorder  = (*Capability)(nil)
	_ capabilityport.HandoffPublisher = (*Capability)(nil)
)
