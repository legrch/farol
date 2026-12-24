package publication

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

var (
	errUnavailable = errors.New("unavailable")
	errStatus      = errors.New("status")
	errUnknownIO   = errors.New("unknown io")
	errPubUnknown  = errors.New("publication unknown")
)

// harness is one Service over real locks, a claim set that reads the
// revocation with the State gate held, and a scripted Store, codec, clock
// and timers. The harness is the Service's Store and codec.
type harness struct {
	ownerErr   func(read int) error // fails one owner read before it inspects
	effects    sync.Mutex
	projection sync.RWMutex
	fence      sync.Mutex
	state      sync.Mutex

	svc     *Service
	claimed []string
	refuse  error // the next claim refusal
	// stateHeld records whether each claim saw the State gate held.
	stateHeld []bool

	status     repo.ApprovalStatus
	statusErr  error
	statuses   int
	snapshot   repo.ApprovalStatus
	snapErr    error
	snapshots  []journal.Phase
	afterSnap  func()
	afterClaim func()

	// Publish.
	updates   []authority.Approval
	updateErr error
	digested  []authority.Approval
	digestErr error

	// Refresh.
	identity     repo.PublicationIdentity
	now          time.Time
	ids          int
	access       port.AccessSnapshot
	participants []string
	owner        func(read int) (repo.ApprovalStatus, *authority.Approval)
	ownerReads   int
	ownerCtx     context.Context
	// ownerHeld records whether each owner read saw the projection held for
	// writing: a held reader lock would still admit another reader.
	ownerHeld    []bool
	notRenewable bool
	renewed      []authority.Approval
	published    int
	renewErr     error
	afterRenew   func()
	// preRefusal is the Store's classified refusal of a publication its own
	// callback declined.
	preRefusal error
	onSnapshot func()
	onOwner    func(context.Context)
	timers     fakeTimers
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{status: repo.ApprovalStatus{Revision: 7}, snapshot: repo.ApprovalStatus{Revision: 5, Generation: 3, ApprovalPresent: true}}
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
		Store: h, Codec: h,
		Identity: func() repo.PublicationIdentity { return h.identity },
		Clock:    func() port.Clock { return h },
		Timers:   &h.timers,
		NewID: func() (string, error) {
			h.ids++
			return "refresh-" + strconv.Itoa(h.ids), nil
		},
		Unavailable:        func() error { return errUnavailable },
		PublicationUnknown: func() error { return errPubUnknown },
	}
}

func (h *harness) Now() time.Time { return h.now }

func (h *harness) WithSnapshot(_ context.Context, participant string, inspect func(port.AccessSnapshot) error) error {
	h.participants = append(h.participants, participant)
	if h.onSnapshot != nil {
		h.onSnapshot()
	}
	return inspect(h.access)
}

func (h *harness) Status(context.Context) (repo.ApprovalStatus, error) {
	h.statuses++
	return h.status, h.statusErr
}

func (h *harness) UpdateApproval(_ context.Context, _ uint64, a authority.Approval) error {
	h.updates = append(h.updates, a)
	return h.updateErr
}

func (h *harness) WithOwnerApproval(ctx context.Context, inspect func(repo.ApprovalStatus, *authority.Approval) error) error {
	h.ownerReads++
	h.ownerCtx = ctx
	held := !h.projection.TryRLock()
	if !held {
		h.projection.RUnlock()
	}
	h.ownerHeld = append(h.ownerHeld, held)
	if h.owner == nil {
		return errUnavailable
	}
	if h.ownerErr != nil {
		if err := h.ownerErr(h.ownerReads); err != nil {
			return err
		}
	}
	status, approval := h.owner(h.ownerReads)
	if h.onOwner != nil {
		h.onOwner(ctx)
	}
	return inspect(status, approval)
}

func (h *harness) Renewable() bool { return !h.notRenewable }

func (h *harness) UpdateApprovalWithPublication(_ context.Context, _ uint64, a authority.Approval, publish func(func() error) error) error {
	h.renewed = append(h.renewed, a)
	if err := publish(func() error { h.published++; return nil }); err != nil {
		if h.preRefusal != nil {
			return h.preRefusal
		}
		return err
	}
	if h.afterRenew != nil {
		h.afterRenew()
	}
	return h.renewErr
}

func (h *harness) TransitionEffectSnapshot(_ context.Context, _ string, phase journal.Phase, _ journal.Receipt) (repo.ApprovalStatus, error) {
	h.snapshots = append(h.snapshots, phase)
	if h.afterSnap != nil {
		h.afterSnap()
	}
	return h.snapshot, h.snapErr
}

func (h *harness) OutcomeUnknown(err error) bool { return errors.Is(err, errUnknownIO) }

func (h *harness) ApprovalDigest(a authority.Approval) (string, error) {
	h.digested = append(h.digested, a)
	return "digest-" + strconv.FormatUint(a.Generation, 10), h.digestErr
}

// fakeTimers records each bound; a test expires the latest timer by hand.
type fakeTimers struct {
	mu      sync.Mutex
	bounds  []time.Duration
	fires   []chan time.Time
	stopped int
	// armed, when set, receives each new timer's bound.
	armed chan time.Duration
}

func (f *fakeTimers) Timer(d time.Duration) (<-chan time.Time, func() bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := make(chan time.Time, 1)
	f.bounds, f.fires = append(f.bounds, d), append(f.fires, c)
	if f.armed != nil {
		select {
		case f.armed <- d:
		default:
		}
	}
	return c, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.stopped++
		return true
	}
}

func (f *fakeTimers) Ticker(time.Duration) (<-chan time.Time, func()) { panic("no ticker") }

// expire fires the latest timer.
func (f *fakeTimers) expire() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fires[len(f.fires)-1] <- time.Time{}
}

// expireFirst fires the first timer: a bounded refresh's own bound.
func (f *fakeTimers) expireFirst() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fires[0] <- time.Time{}
}

// counts reports how many timers were made and stopped.
func (f *fakeTimers) counts() (made, stopped int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.bounds), f.stopped
}

// mutexHeld reports whether m is held, releasing it at once when free.
func mutexHeld(m *sync.Mutex) bool {
	if m.TryLock() {
		m.Unlock()
		return false
	}
	return true
}
