package settings

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// tellable reports a measurement that no publication has carried, where one could
// carry it now.
func (s *Capability) tellable(ctx context.Context) bool {
	return s.authority != nil && s.behind() && !s.lost() && s.doubted == nil && !s.restricted(ctx)
}

// amend tells the publication that serves the saved document what was measured
// since, after a write that withdrew nothing. That is no part of the write: a
// failure changes nothing in its answer, and the next write tries again.
func (s *Capability) amend(ctx context.Context) {
	if s.tellable(ctx) {
		_ = s.amending(ctx)
	}
}

// errServed joins the failure of a withdrawal after which not even the engine
// can say that the approval is no longer served.
var errServed = errors.New("settings: the approval may still be served")

// withdraw stops serving the approval and shows that: none is served in any
// state from here on, whether or not a publication follows, and also where the
// call failed, since it may have taken effect. Where it failed for anything but
// a Stop, the engine holds by itself.
func (s *Capability) withdraw(ctx context.Context) (peerport.DocumentPublisher, error) {
	publisher, err := s.authority.Withdraw(ctx)
	if err != nil && !refusedByStop(err) && s.authority.Hold(context.WithoutCancel(ctx)) != nil {
		err = errors.Join(err, errServed)
	}
	s.mu.Lock()
	s.mark()
	s.mu.Unlock()
	return publisher, err
}

// serving records that a publication is about to be asked: none is owed, and
// the withdrawal before it is used up.
func (s *Capability) serving() {
	s.withdrawn, s.inherited = false, false
	s.mu.Lock()
	s.owed, s.heldBack = false, false
	s.mu.Unlock()
}

// refusedByStop says a pending original Stop is what refused a serving call.
// The refusal names it, so a Stop that is over before the refusal is judged
// changes nothing. The serving authority answers nothing then: nothing is
// served, nothing is in doubt and the document stays as readable as it was.
func refusedByStop(err error) bool {
	return errors.Is(err, domain.ErrStopPending) && failure.Of(err) != failure.Unknown
}

// restricted says an original Stop is pending now, which refuses every serving
// call. Only for what was not asked: a refused call is judged by its refusal.
func (s *Capability) restricted(ctx context.Context) bool {
	if s.deps.Stops == nil {
		return false
	}
	restricted, err := s.deps.Stops.StopRestricted(ctx)
	return err == nil && restricted
}

// unwritten says that a Stop begun after the withdrawal had the store refuse the
// publication before writing: the approval stays withdrawn, nothing is in doubt.
func (s *Capability) unwritten(err error) bool {
	if !refusedByStop(err) {
		return false
	}
	s.withdrawn = true
	return true
}

// unserved records that a Stop kept a publication from being made: the approval
// is still owed. The caller holds the turn.
func (s *Capability) unserved() {
	s.mu.Lock()
	s.owed = true
	s.mu.Unlock()
}

// distrust keeps the failure of a serving call: it may have completed, so it
// is not made again.
func (s *Capability) distrust(err error) {
	s.lose()
	s.cut = &cut{err: err}
}

// doubt keeps the failure of a withdrawal. It takes away only, so the writer
// goes on: it saves what takes access away and serves nothing.
func (s *Capability) doubt(err error) {
	if s.deps.Delivery && s.doubted == nil {
		s.doubted = err
	}
}

// fence marks the loss and withdraws the approval once. No publication
// follows: authority stays withdrawn until a supported recovery. The
// withdrawal is owed whatever became of the request that found the loss, so it
// has its own time limit and not the caller's.
func (s *Capability) fence(ctx context.Context) error {
	s.lose()
	if s.cut != nil {
		return s.cut.err
	}
	s.cut = &cut{}
	// An unused publication already proves the approval is not served, and the
	// authority must not be asked again.
	if s.withdrawn || s.authority == nil {
		return nil
	}
	owed, done := s.deps.Deadlines.WithTimeout(context.WithoutCancel(ctx), withdrawalLimit)
	defer done()
	if _, err := s.withdraw(owed); err != nil {
		s.cut.err = err
		return err
	}
	s.withdrawn = true
	return nil
}
