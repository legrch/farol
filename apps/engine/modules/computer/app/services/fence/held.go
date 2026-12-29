package fence

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// Kept keeps the one drain a peer took until the peer gives it up or is gone.
type Kept struct {
	service *Service
	records repo.RetiredMutations

	// turn guards what follows: one value in it is the right to use it.
	turn   chan struct{}
	held   *Hold
	closed bool
}

// Keep holds drains of s. records are the mutations an earlier release left.
func Keep(s *Service, records repo.RetiredMutations) *Kept {
	return &Kept{service: s, records: records, turn: make(chan struct{}, 1)}
}

type KeptResult struct{}

// Drain takes the fence alone and keeps it. It waits for nobody. Under the fence
// it asks for the mutations of an earlier release: an update replaces nothing
// over one that is not settled, and a refused drain keeps no fence.
func (k *Kept) Drain(ctx context.Context, _ DrainCommand) (*KeptResult, error) {
	k.turn <- struct{}{}
	defer func() { <-k.turn }()
	switch {
	case k.closed:
		return nil, lifecycle.ErrAbsent
	case k.held != nil:
		return nil, domain.ErrBusy
	}
	taken, err := k.service.Drain(ctx, DrainCommand{})
	if err != nil {
		return nil, err
	}
	if refused := k.settled(ctx); refused != nil {
		if taken.Lock.Release() != nil {
			return nil, domain.ErrRelease
		}
		return nil, refused
	}
	k.held = taken.Lock
	return &KeptResult{}, nil
}

// settled is nil only where every record was read and is settled.
func (k *Kept) settled(ctx context.Context) error {
	settled, err := k.records.Settled(ctx)
	if err != nil {
		return domain.ErrRecords
	}
	if !settled {
		return domain.ErrUnsettled
	}
	return nil
}
