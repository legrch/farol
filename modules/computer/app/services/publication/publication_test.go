package publication

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/legrch/farol/modules/computer/app/port"
	journal "github.com/legrch/farol/modules/computer/domain/journal"
)

var (
	errUnavailable = errors.New("unavailable")
	errStatus      = errors.New("status")
)

// harness is one Service over real locks, a claim set that reads the
// revocation with the State gate held, and scripted Store reads.
type harness struct {
	effects    sync.Mutex
	projection sync.RWMutex
	fence      sync.Mutex
	state      sync.Mutex

	svc     *Service
	claimed []string
	refuse  error // the next claim refusal
	// stateHeld records whether each claim saw the State gate held.
	stateHeld []bool

	status     port.ApprovalStatus
	statusErr  error
	statuses   int
	snapshot   port.ApprovalStatus
	snapErr    error
	snapshots  []journal.Phase
	afterSnap  func()
	afterClaim func()
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{status: port.ApprovalStatus{Revision: 7}, snapshot: port.ApprovalStatus{Revision: 5, Generation: 3, ApprovalPresent: true}}
	svc, err := New(h.dependencies())
	if err != nil {
		t.Fatal(err)
	}
	h.svc = svc
	return h
}

func (h *harness) dependencies() Dependencies {
	return Dependencies{Effects: &h.effects, Projection: &h.projection, Fence: &h.fence, State: &h.state,
		Claims: func(state Gate, revoked func() bool) (Claims, error) {
			return ClaimFunc(func(operation string) error {
				state.Lock()
				defer state.Unlock()
				h.stateHeld = append(h.stateHeld, !h.state.TryLock())
				if h.afterClaim != nil {
					defer h.afterClaim()
				}
				if revoked() || operation == "" {
					return errUnavailable
				}
				if h.refuse != nil {
					err := h.refuse
					h.refuse = nil
					return err
				}
				h.claimed = append(h.claimed, operation)
				return nil
			}), nil
		},
		Status: func(context.Context) (port.ApprovalStatus, error) {
			h.statuses++
			return h.status, h.statusErr
		},
		Continuity: func(_ context.Context, original string, phase journal.Phase, planned journal.Receipt) (port.ApprovalStatus, error) {
			h.snapshots = append(h.snapshots, phase)
			if h.afterSnap != nil {
				h.afterSnap()
			}
			return h.snapshot, h.snapErr
		},
		Unavailable: func() error { return errUnavailable },
	}
}

// mutexHeld reports whether m is held, releasing it at once when free.
func mutexHeld(m *sync.Mutex) bool {
	if m.TryLock() {
		m.Unlock()
		return false
	}
	return true
}
