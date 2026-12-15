package session

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/domain/connector"
)

// Fixture is a test seam over one Service; production code never constructs
// it. Hold is its one admission-taking method, used by the boot admission
// tests and by this package's harness. Every other method sets or reads slot
// state directly for the boot connector tests that predate this package
// (Install, ReplaceCurrent, MarkClosing, and the rest) and takes no admission,
// exactly like the field accesses it replaces. Those methods are removed in
// P6e, when those tests move next to the operations they exercise.
type Fixture[A any] struct{ s *Service[A] }

// FixtureOf returns the test seam of s.
func FixtureOf[A any](s *Service[A]) Fixture[A] { return Fixture[A]{s: s} }

// Hold takes the Service's one admission for a test that must prove an
// effect waits for it, and returns its release. A nil or ended context, or
// one that ends while waiting, is refused with the Service's refusal and
// takes nothing. A second release panics.
func (f Fixture[A]) Hold(ctx context.Context) (release func(), err error) {
	if err := f.s.enter(ctx); err != nil {
		return nil, err
	}
	released := false
	return func() {
		if released {
			panic("session: hold released twice")
		}
		released = true
		f.s.admission.Leave()
	}, nil
}

// Install makes a started slot current, as a completed Open leaves it, with
// what it reports. It starts no renewal.
func (f Fixture[A]) Install(spec SlotSpec[A], opened connector.Opened) *Slot[A] {
	slot := f.s.install(spec)
	slot.opened = opened
	slot.startupUncertain = false
	return slot
}

// Current reads the current slot without the admission.
func (f Fixture[A]) Current() *Slot[A] { return f.s.current }

// ReplaceCurrent makes slot current, nil for none, and returns the previous.
func (f Fixture[A]) ReplaceCurrent(slot *Slot[A]) *Slot[A] {
	previous := f.s.current
	f.s.current = slot
	return previous
}

// CopyCurrent returns a distinct slot with the current slot's state.
func (f Fixture[A]) CopyCurrent() *Slot[A] {
	copy := *f.s.current
	return &copy
}

// MarkClosing sets the current slot's closing flag.
func (f Fixture[A]) MarkClosing(closing bool) { f.s.current.closing = closing }

// MarkStartupUncertain makes the current slot's startup uncertain again.
func (f Fixture[A]) MarkStartupUncertain() { f.s.current.startupUncertain = true }

// SetStatusCheck sets the current slot's expected and acknowledged status
// check IDs.
func (f Fixture[A]) SetStatusCheck(expected, acknowledged string) {
	f.s.current.expectedStatusCheckID, f.s.current.statusCheckID = expected, acknowledged
}

// WrapTransport replaces the current slot's transport with wrap's result.
func (f Fixture[A]) WrapTransport(wrap func(port.ConnectorTransport) port.ConnectorTransport) {
	f.s.current.transport = wrap(f.s.current.transport)
}

// Renewal is the current slot's renewal cancel and join, nil before it
// started.
func (f Fixture[A]) Renewal() (context.CancelFunc, <-chan struct{}) {
	if f.s.current == nil || f.s.current.renewalDone == nil {
		return nil, nil
	}
	return f.s.current.renewalCancel, f.s.current.renewalDone
}

// CloseSlot closes the current slot without the admission or a retained
// participant, as Shutdown does.
func (f Fixture[A]) CloseSlot(ctx context.Context, originalStopParent string) error {
	return f.s.closeSlot(ctx, originalStopParent, false)
}

// RecentOpens counts the Open attempts inside the window.
func (f Fixture[A]) RecentOpens() int { return len(f.s.recentOpens) }

// Closed is the kept closed origin, nil when there is none. Tests may change
// it in place.
func (f Fixture[A]) Closed() *Closed[A] { return f.s.closed }

// ClosedDigest is the digest of the original Close acknowledgement.
func (f Fixture[A]) ClosedDigest() string { return f.s.closedDigest }

// ClosedParent is the original Stop parent of the kept Close.
func (f Fixture[A]) ClosedParent() string { return f.s.closedParentID }

// SetClosedParent sets the original Stop parent of the kept Close.
func (f Fixture[A]) SetClosedParent(parentID string) { f.s.closedParentID = parentID }

// Retained is the retained participant, nil when there is none.
func (f Fixture[A]) Retained() *Participant { return f.s.retained }
