//go:build unix

package tunnel

import (
	"errors"
	"syscall"
	"time"

	"github.com/legrch/farol/modules/computer/app/ports/client"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

var errStopUnconfirmed = failure.New(failure.Unknown, "CONNECTOR_STOP_UNCONFIRMED")

// Stop ends the owned group and withdraws a start that has spawned nothing. It
// does not wait for a preparation or a configuration. An unresolved start or
// configuration refuses: there is no group whose end would settle it.
func (s *Supervisor) Stop() error {
	s.mutex.Lock()
	if !s.settleStartHeld() {
		s.mutex.Unlock()
		return errStopUnconfirmed
	}
	unresolved, current := s.uncertain != nil || s.unconfigured, s.current
	if !unresolved && current != nil {
		current.health, current.life.phase, current.life.announced = "", client.TunnelClosing, -1
	}
	s.mutex.Unlock()
	if unresolved {
		return errStopUnconfirmed
	}
	if current == nil {
		return nil
	}
	if !s.end(current, s.limits.grace, s.limits.kill) {
		s.reportUnconfirmed(current)
		return errStopUnconfirmed
	}
	s.forget(current)
	return nil
}

// end sends TERM to the group, waits out the grace period, sends KILL and then
// asks until the group is gone or limit passed. It reports only that proof.
// Signals are sent only while the anchor is not reaped.
func (s *Supervisor) end(r *run, grace, limit time.Duration) bool {
	r.ending.Lock()
	defer r.ending.Unlock()
	if r.gone.Load() {
		return true
	}
	group := r.process.group
	if !r.reaped {
		// A signal's error proves nothing either way; the question below does.
		_ = s.system.signal(-group, syscall.SIGTERM)
		// The whole period: the anchor ignores TERM, so its end says nothing
		// about the other members.
		<-s.system.after(grace)
		s.mutex.Lock()
		r.life.forced = true
		s.mutex.Unlock()
		_ = s.system.signal(-group, syscall.SIGKILL)
	}
	deadline := s.system.now().Add(limit)
	if !r.reaped {
		if !s.anchorEnded(r, limit) {
			return false
		}
		r.process.reap()
		r.reaped = true
		s.reportReaped(r)
	}
	for {
		// Only "no such process group" is an end. A group of ended members that
		// are not collected yet answers EPERM on macOS and success on Linux.
		if errors.Is(s.system.signal(-group, 0), syscall.ESRCH) {
			r.gone.Store(true)
			return true
		}
		if !s.system.now().Before(deadline) {
			return false
		}
		<-s.system.after(s.limits.probe)
	}
}

func (s *Supervisor) anchorEnded(r *run, limit time.Duration) bool {
	select {
	case <-r.process.ended:
		return true
	default:
	}
	select {
	case <-r.process.ended:
		return true
	case <-s.system.after(limit):
		return false
	}
}
