package selection

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// HostRead is the trusted launcher's optional selected read of one host. It
// reuses one original Task reader and owns no client, admission, journal or
// native qualification. Normal startup leaves none.
type HostRead struct {
	HostID string
	Reader client.SelectedReader
}

// SlotLease admits one read of a slot: the deadline of its lease and a check that
// the lease still holds.
type SlotLease = func(context.Context) (time.Time, func(context.Context) error, error)

// SlotDependencies are what one slot is read over. WithDeadline is the context
// function of that name.
type SlotDependencies struct {
	Owner        peer.SelectedOwner
	Lease        SlotLease
	WithDeadline func(context.Context, time.Time) (context.Context, context.CancelFunc)
}

// Slot is the selected read of one connector slot, sealed to the publication it
// was taken from.
type Slot struct {
	fence *Fence
	d     SlotDependencies
}

// Open seals this read to what its owner publishes now. An absent or unsealable
// read opens none.
func (h *HostRead) Open(ctx context.Context, d SlotDependencies) *Slot {
	if h == nil {
		return nil
	}
	fence, err := Seal(ctx, h.HostID, h.Reader, d.Owner)
	if err != nil {
		return nil
	}
	return &Slot{fence: fence, d: d}
}

// Published is what the slot is sealed to.
func (s *Slot) Published() peer.SelectedPublication { return s.fence.Published() }

// Read takes one lease, which narrows this one read: it creates no Task or Chat
// parent, and cannot grow after IO.
func (s *Slot) Read(ctx context.Context, query ReadQuery) (*ReadResult, error) {
	deadline, current, err := s.d.Lease(ctx)
	if err != nil {
		return nil, task.ErrUnavailable
	}
	readCtx, cancel := s.d.WithDeadline(ctx, deadline)
	defer cancel()
	thread, err := s.fence.Read(readCtx, peer.SelectedLease{Deadline: deadline, Current: current}, query.IncludeResult)
	if err != nil {
		return nil, err
	}
	return &ReadResult{Thread: *thread}, nil
}
