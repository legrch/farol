// Package handoff owns clean retirement of empty, never-dispatched or exactly
// retained completed registries. It creates no restored conversation handles.
// Trusted boot owns root/host qualification and exact successor construction.
package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

// The handoff codes live in the Chat domain; these names keep their identity.
type Code = domainhandoff.Code

const (
	Invalid   = domainhandoff.Invalid
	Refused   = domainhandoff.Refused
	Nonempty  = domainhandoff.Nonempty
	Unknown   = domainhandoff.Unknown
	Cancelled = domainhandoff.Cancelled
)

type Service struct {
	guard     domainowner.Gate
	store     repo.HandoffStore
	uncertain bool
	knownHead [32]byte
}

func New(store repo.HandoffStore) (*Service, error) {
	if store == nil {
		return nil, Invalid
	}
	guard := store.Guard()
	if guard == nil {
		return nil, Invalid
	}
	return &Service{store: store, guard: guard}, nil
}
func (s *Service) check(ctx context.Context) error {
	if s == nil || s.store == nil || ctx == nil {
		return Invalid
	}
	if s.uncertain {
		return Unknown
	}
	if ctx.Err() != nil {
		return Cancelled
	}
	return nil
}
func (s *Service) load(ctx context.Context) (*domainhandoff.Head, error) {
	h, err := s.store.Load(ctx)
	if err != nil || ctx.Err() != nil || h == nil {
		s.markUnknown(ctx)
		return nil, Unknown
	}
	if h.Record == nil {
		if h.Digest != ([32]byte{}) || h.EmptyRetirementChain {
			s.markUnknown(ctx)
			return nil, Unknown
		}
		return &domainhandoff.Head{}, nil
	}
	d, e := s.store.Digest(domainhandoff.CopyRecord(*h.Record))
	if h.Record.Validate() != nil || e != nil || h.Digest == ([32]byte{}) || d != h.Digest || (h.EmptyRetirementChain && len(h.Record.Receipt.Write.Turns) != 0) {
		s.markUnknown(ctx)
		return nil, Unknown
	}
	r := domainhandoff.CopyRecord(*h.Record)
	return &domainhandoff.Head{Record: &r, Digest: h.Digest, EmptyRetirementChain: h.EmptyRetirementChain}, nil
}

// admit judges the transition from h to r before any store IO and returns the
// digest the store's reply must carry.
func (s *Service) admit(h *domainhandoff.Head, r domainhandoff.Record) ([32]byte, error) {
	if err := r.ValidateTransition(h.Record, h.Digest); err != nil {
		return [32]byte{}, err
	}
	want, e := s.store.Digest(domainhandoff.CopyRecord(r))
	if e != nil || want == ([32]byte{}) {
		return [32]byte{}, Invalid
	}
	return want, nil
}
func (s *Service) publish(ctx context.Context, h *domainhandoff.Head, r domainhandoff.Record) (*domainhandoff.Head, error) {
	want, err := s.admit(h, r)
	if err != nil {
		return nil, err
	}
	got, err := s.store.Publish(ctx, h.Digest, domainhandoff.CopyRecord(r))
	return s.confirm(ctx, h, r, want, got, err)
}

// confirm accepts a store reply only if it is exactly the admitted record at
// its digest; any other is unknown.
func (s *Service) confirm(ctx context.Context, h *domainhandoff.Head, r domainhandoff.Record, want [32]byte, got *domainhandoff.Head, err error) (*domainhandoff.Head, error) {
	if err != nil || ctx.Err() != nil || got == nil || got.Record == nil || got.Digest != want {
		s.markUnknown(ctx)
		return nil, Unknown
	}
	emptyChain := (h.Record == nil || h.EmptyRetirementChain) && len(r.Receipt.Write.Turns) == 0
	if got.Record.Validate() != nil || !domainhandoff.SameRecord(*got.Record, r) || got.EmptyRetirementChain != emptyChain {
		s.markUnknown(ctx)
		return nil, Unknown
	}
	copy := domainhandoff.CopyRecord(r)
	s.knownHead = got.Digest
	return &domainhandoff.Head{Record: &copy, Digest: got.Digest, EmptyRetirementChain: emptyChain}, nil
}

func (s *Service) markUnknown(ctx context.Context) {
	if !s.uncertain {
		s.uncertain = true
		// Cancellation after possible publication cannot suppress its uncertainty
		// fence. This is a distinct one-shot fence, never a publication retry.
		_ = s.store.Fence(context.WithoutCancel(ctx))
	}
}

// Opener opens the handoff owner over a recovery's fresh store.
type Opener struct{}

// Open returns New's owner or its error, never a nil owner with nil error.
func (Opener) Open(store repo.HandoffStore) (capability.RecoveryHandoff, error) {
	service, err := New(store)
	if err != nil {
		return nil, err
	}
	return owner{service}, nil
}

var _ capability.RecoveryHandoffs = Opener{}

// CaptureCommand names one publication of the actual origin's retirement.
type CaptureCommand struct {
	Binding   domainhandoff.Binding
	HandoffID string
	Origin    repo.CleanRetirement
}

type CaptureResult struct{ Publication domainhandoff.Publication }

// ObserveTerminalCommand is the trusted host's observation of its exact child.
type ObserveTerminalCommand struct{ Terminal domainhandoff.Terminal }

// ObserveTerminalResult is the provisional step its caller settles.
type ObserveTerminalResult struct{ Preparation repo.HandoffPreparation }

// ConsumeCommand consumes the recorded terminated publication for one successor.
type ConsumeCommand struct {
	Publication domainhandoff.Publication
	Consumption domainhandoff.Consumption
}

// ConsumeResult pairs proof with the ONLY next scope consumed in durable storage.
// Existing CleanRetirement cannot inspect NewAfterRetirement's next argument:
// trusted boot MUST pass this exact Scope to that constructor. Never expose proof
// through wire DTOs. Lost launch/open/handshake cannot replay Consume.
type ConsumeResult struct {
	Scope   journal.Scope
	Proof   repo.CleanRetirement
	History *HistoryOrigin
}
