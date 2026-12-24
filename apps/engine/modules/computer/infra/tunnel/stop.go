//go:build unix

package tunnel

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"syscall"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

var errStopUnconfirmed = failure.New(failure.Unknown, "CONNECTOR_STOP_UNCONFIRMED")

// A configuration or a start after a Stop whose end is unknown: nothing is run,
// and the code says why.
var errStartUnstopped = failure.New(failure.Refused, errStopUnconfirmed.Code())

// Stop ends the owned group and withdraws a start that has spawned nothing. It
// does not wait for a preparation or a configuration. An unresolved start or
// configuration refuses: there is no group whose end would settle it. A Stop
// that ended unknown is final: every later one answers the same and signals
// nothing. A client this supervisor does not own is another matter: while one
// holds the client's lock the answer is errClientHeld, and a later Stop asks
// again.
func (s *Supervisor) Stop() error {
	s.stopping.Lock()
	defer s.stopping.Unlock()
	s.mutex.Lock()
	unstopped := s.unstopped
	s.mutex.Unlock()
	if unstopped {
		return errStopUnconfirmed
	}
	err := s.Shutdown()
	if err != nil {
		s.mutex.Lock()
		s.unstopped = true
		s.mutex.Unlock()
		return err
	}
	return s.awaitLeft(context.Background())
}

// awaitLeft answers for a client this supervisor does not own: one an earlier
// backend left, or one that got out of its group. It holds the lock. Its end is
// waited for as a start waits, it is never signalled, and nothing becomes final.
// Where no start ever made the lock there is nothing to ask.
func (s *Supervisor) awaitLeft(ctx context.Context) error {
	if _, err := os.Lstat(lockFile(s.config.Root)); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	lock, err := s.awaitLock(ctx, nil, nil)
	if errors.Is(err, errClientHeld) {
		return errClientHeld
	}
	if err != nil {
		return errStopUnconfirmed
	}
	_ = lock.Close()
	return nil
}

// Left asks that question alone and stops nothing.
func (s *Supervisor) Left(ctx context.Context) error { return s.awaitLeft(ctx) }

// Held says that a client, or what it started, holds the lock under root. It
// asks once, waits for nothing and signals nothing. Where it cannot be asked the
// lock counts as held.
func Held(root string) bool {
	if _, err := os.Lstat(lockFile(root)); errors.Is(err, fs.ErrNotExist) {
		return false
	}
	lock, _ := tryLock(lockFile(root))
	if lock == nil {
		return true
	}
	_ = lock.Close()
	return false
}

// Unowned is the Stop of a backend that has built no supervisor yet: it asks the
// lock under root as every Stop does.
func Unowned(root string) error {
	return supervisor(Config{Root: root}).Stop()
}

// Shutdown is the owner's own close: it tries the end however an earlier Stop
// came out.
func (s *Supervisor) Shutdown() error {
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
		ended := r.process.reap()
		r.reaped = true
		s.reportReaped(r, ended)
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
