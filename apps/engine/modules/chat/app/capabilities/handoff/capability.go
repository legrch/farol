// Package handoff owns clean retirement of empty, never-dispatched or exactly
// retained completed registries. It creates no restored conversation handles.
// Trusted boot owns root/host qualification and exact successor construction.
package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

// Capability is the one owner of the handoff record of this start.
type Capability struct {
	guard     domainowner.Gate
	store     repo.HandoffStore
	uncertain bool
	knownHead [32]byte
}

func New(store repo.HandoffStore) (*Capability, error) {
	if store == nil {
		return nil, domainhandoff.Invalid
	}
	guard := store.Guard()
	if guard == nil {
		return nil, domainhandoff.Invalid
	}
	return &Capability{store: store, guard: guard}, nil
}

func (s *Capability) check(ctx context.Context) error {
	if s == nil || s.store == nil || ctx == nil {
		return domainhandoff.Invalid
	}
	if s.uncertain {
		return domainhandoff.Unknown
	}
	if ctx.Err() != nil {
		return domainhandoff.Cancelled
	}
	return nil
}

func (s *Capability) load(ctx context.Context) (*domainhandoff.Head, error) {
	h, err := s.store.Load(ctx)
	if err != nil || ctx.Err() != nil || h == nil {
		s.markUnknown(ctx)
		return nil, domainhandoff.Unknown
	}
	if h.Record == nil {
		if h.Digest != ([32]byte{}) || h.EmptyRetirementChain {
			s.markUnknown(ctx)
			return nil, domainhandoff.Unknown
		}
		return &domainhandoff.Head{}, nil
	}
	d, e := s.store.Digest(domainhandoff.CopyRecord(*h.Record))
	if h.Record.Validate() != nil || e != nil || h.Digest == ([32]byte{}) || d != h.Digest || (h.EmptyRetirementChain && len(h.Record.Receipt.Write.Turns) != 0) {
		s.markUnknown(ctx)
		return nil, domainhandoff.Unknown
	}
	r := domainhandoff.CopyRecord(*h.Record)
	return &domainhandoff.Head{Record: &r, Digest: h.Digest, EmptyRetirementChain: h.EmptyRetirementChain}, nil
}

// admit judges the transition from h to r before any store IO and returns the
// digest the store's reply must carry.
func (s *Capability) admit(h *domainhandoff.Head, r domainhandoff.Record) ([32]byte, error) {
	if err := r.ValidateTransition(h.Record, h.Digest); err != nil {
		return [32]byte{}, err
	}
	want, e := s.store.Digest(domainhandoff.CopyRecord(r))
	if e != nil || want == ([32]byte{}) {
		return [32]byte{}, domainhandoff.Invalid
	}
	return want, nil
}

// confirm accepts a store reply only if it is exactly the admitted record at
// its digest; any other is unknown.
func (s *Capability) confirm(ctx context.Context, h *domainhandoff.Head, r domainhandoff.Record, want [32]byte, got *domainhandoff.Head, err error) (*domainhandoff.Head, error) {
	if err != nil || ctx.Err() != nil || got == nil || got.Record == nil || got.Digest != want {
		s.markUnknown(ctx)
		return nil, domainhandoff.Unknown
	}
	emptyChain := (h.Record == nil || h.EmptyRetirementChain) && len(r.Receipt.Write.Turns) == 0
	if got.Record.Validate() != nil || !domainhandoff.SameRecord(*got.Record, r) || got.EmptyRetirementChain != emptyChain {
		s.markUnknown(ctx)
		return nil, domainhandoff.Unknown
	}
	copy := domainhandoff.CopyRecord(r)
	s.knownHead = got.Digest
	return &domainhandoff.Head{Record: &copy, Digest: got.Digest, EmptyRetirementChain: emptyChain}, nil
}

func (s *Capability) publish(ctx context.Context, h *domainhandoff.Head, r domainhandoff.Record) (*domainhandoff.Head, error) {
	want, err := s.admit(h, r)
	if err != nil {
		return nil, err
	}
	got, err := s.store.Publish(ctx, h.Digest, domainhandoff.CopyRecord(r))
	return s.confirm(ctx, h, r, want, got, err)
}

func (s *Capability) markUnknown(ctx context.Context) {
	if !s.uncertain {
		s.uncertain = true
		// Cancellation after possible publication cannot suppress its uncertainty
		// fence. This is a distinct one-shot fence, never a publication retry.
		_ = s.store.Fence(context.WithoutCancel(ctx))
	}
}

var (
	_ capability.HandoffRecorder  = (*Capability)(nil)
	_ capability.HandoffPublisher = (*Capability)(nil)
)
