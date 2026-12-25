// Package inspection runs the closed Computer store inspections that trusted
// recovery composition joins with its own claims. It adds no policy: each
// operation delegates once to its port, keeps the visitor synchronous and
// returns the store's error unchanged. Lock order across operations belongs to
// the caller, which nests a mutation inspection inside an access visitor.
package inspection

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// ErrUnavailable reports a service built without its stores. It is an internal
// sentinel matched by identity, not a public outcome code.
var ErrUnavailable = errors.New("computer inspection unavailable")

type Service struct {
	access   repo.ClosedAccessInspector
	mutation repo.ClosedMutationInspector
}

func New(access repo.ClosedAccessInspector, mutation repo.ClosedMutationInspector) *Service {
	return &Service{access: access, mutation: mutation}
}

type InspectAccessQuery struct {
	Root     string
	Binding  repo.ClosedAccessBinding
	Expected [32]byte
	Visit    func(repo.ClosedAccessInspection) error
}
type InspectAccessResult struct{}

type InspectSettledQuery struct {
	Root      repo.ClosedMutationRoot
	Selection repo.ClosedMutationSelection
	Expected  []repo.ClosedSettledRecord
	Visit     func(repo.ClosedSettledInspection) error
}
type InspectSettledResult struct{}

type InspectInterruptedQuery struct {
	Root      repo.ClosedMutationRoot
	Selection repo.ClosedMutationSelection
	Expected  []repo.ClosedSettledRecord
	Visit     func(repo.ClosedInterruptedInspection) error
}
type InspectInterruptedResult struct{}

// An empty BeforeBootSession selects the ordinary preserved inspection; any
// other value selects the machine-restart variant with that pinned session.
type InspectPreservedQuery struct {
	Root              repo.ClosedMutationRoot
	Selection         repo.ClosedMutationSelection
	Expected          []repo.ClosedPreservedRecord
	BeforeBootSession string
	Visit             func(repo.ClosedPreservedInspection) error
}
type InspectPreservedResult struct{}

type InspectClosedEmptyQuery struct {
	Root  repo.ClosedMutationRoot
	Visit func(repo.ClosedEmptyInspection) error
}
type InspectClosedEmptyResult struct{}

type InspectOwnerQuery struct {
	Root      repo.ClosedMutationRoot
	Selection repo.ClosedMutationSelection
	Expected  []repo.ClosedOwnerRecord
	Visit     func(repo.ClosedOwnerInspection) error
}
type InspectOwnerResult struct{}

type InspectEmptyQuery struct{ Root repo.ClosedMutationRoot }
type InspectEmptyResult struct{ Inspection repo.ClosedEmptyInspection }

func (s *Service) InspectAccess(ctx context.Context, q InspectAccessQuery) (*InspectAccessResult, error) {
	if s == nil || s.access == nil {
		return nil, ErrUnavailable
	}
	if err := s.access.InspectAccess(ctx, q.Root, q.Binding, q.Expected, q.Visit); err != nil {
		return nil, err
	}
	return &InspectAccessResult{}, nil
}

func (s *Service) InspectSettled(ctx context.Context, q InspectSettledQuery) (*InspectSettledResult, error) {
	if s == nil || s.mutation == nil {
		return nil, ErrUnavailable
	}
	if err := s.mutation.InspectSettled(ctx, q.Root, q.Selection, q.Expected, q.Visit); err != nil {
		return nil, err
	}
	return &InspectSettledResult{}, nil
}

func (s *Service) InspectInterrupted(ctx context.Context, q InspectInterruptedQuery) (*InspectInterruptedResult, error) {
	if s == nil || s.mutation == nil {
		return nil, ErrUnavailable
	}
	if err := s.mutation.InspectInterrupted(ctx, q.Root, q.Selection, q.Expected, q.Visit); err != nil {
		return nil, err
	}
	return &InspectInterruptedResult{}, nil
}

func (s *Service) InspectPreserved(ctx context.Context, q InspectPreservedQuery) (*InspectPreservedResult, error) {
	if s == nil || s.mutation == nil {
		return nil, ErrUnavailable
	}
	var err error
	if q.BeforeBootSession == "" {
		err = s.mutation.InspectPreserved(ctx, q.Root, q.Selection, q.Expected, q.Visit)
	} else {
		err = s.mutation.InspectPreservedAfterRestart(ctx, q.Root, q.Selection, q.Expected, q.BeforeBootSession, q.Visit)
	}
	if err != nil {
		return nil, err
	}
	return &InspectPreservedResult{}, nil
}

func (s *Service) InspectClosedEmpty(ctx context.Context, q InspectClosedEmptyQuery) (*InspectClosedEmptyResult, error) {
	if s == nil || s.mutation == nil {
		return nil, ErrUnavailable
	}
	if err := s.mutation.InspectClosedEmpty(ctx, q.Root, q.Visit); err != nil {
		return nil, err
	}
	return &InspectClosedEmptyResult{}, nil
}

func (s *Service) InspectOwner(ctx context.Context, q InspectOwnerQuery) (*InspectOwnerResult, error) {
	if s == nil || s.mutation == nil {
		return nil, ErrUnavailable
	}
	if err := s.mutation.InspectOwner(ctx, q.Root, q.Selection, q.Expected, q.Visit); err != nil {
		return nil, err
	}
	return &InspectOwnerResult{}, nil
}

func (s *Service) InspectEmpty(ctx context.Context, q InspectEmptyQuery) (*InspectEmptyResult, error) {
	if s == nil || s.mutation == nil {
		return nil, ErrUnavailable
	}
	v, err := s.mutation.InspectEmpty(ctx, q.Root)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, ErrUnavailable
	}
	return &InspectEmptyResult{Inspection: *v}, nil
}
