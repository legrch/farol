//go:build unix

package tunnel

import (
	"context"
	"os"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// The lifecycle gate. One claim at a time covers what may change what the
// supervisor owns: a configuration until its outcome is recorded, or a start
// until what it spawned is registered. A second one is refused, not queued.
// Every method here takes mutex itself unless its name says it is held.

// A start after an unknown configuration: nothing is spawned, and the code says
// why.
var errStartUnconfigured = failure.New(failure.Refused, configureUnknown)

type stage int

const (
	configuring stage = iota + 1
	// preparing is a start that has spawned nothing: Stop takes its claim.
	preparing
	// spawning is the one attempt: Stop gives it a bounded time.
	spawning
)

type claim struct {
	stage stage // Guarded by Supervisor.mutex.
	// withdraw ends the context of a start's preparation.
	withdraw context.CancelFunc
	// lock is the one a preparation took. Guarded by Supervisor.mutex.
	lock     *os.File
	released chan struct{} // Closed once the claim no longer holds the gate.
}

// claimStart opens the preparation of a start. The identity of an unresolved
// start is answered before anything else is asked.
func (s *Client) claimStart(withdraw context.CancelFunc) (*claim, *clientport.TunnelStarted, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	switch {
	case s.uncertain != nil:
		unresolved := *s.uncertain
		return nil, &unresolved, nil
	case s.unconfigured:
		return nil, nil, errStartUnconfigured
	case s.unstopped:
		return nil, nil, errStartUnstopped
	case s.claim != nil:
		return nil, nil, errAlreadyRunning
	}
	s.claim = &claim{
		stage:    preparing,
		withdraw: withdraw,
		released: make(chan struct{}),
	}
	return s.claim, nil, nil
}

func (s *Client) claimConfiguration() (*claim, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	switch {
	case s.unconfigured:
		return nil, errConfigureUnknown
	case s.unstopped:
		return nil, errStartUnstopped
	case s.uncertain != nil || s.claim != nil:
		return nil, errAlreadyRunning
	}
	s.claim = &claim{
		stage:    configuring,
		released: make(chan struct{}),
	}
	return s.claim, nil
}

func (s *Client) release(held *claim) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.releaseHeld(held)
}

// releaseHeld opens the gate if held still holds it; mutex is held.
func (s *Client) releaseHeld(held *claim) {
	if s.claim == held {
		s.claim = nil
		close(held.released)
	}
}

// dispatch is the last question before a spawn: whether the start still holds
// the gate. From a yes on, Stop waits for it and no longer takes it.
func (s *Client) dispatch(held *claim) bool {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.claim != held {
		return false
	}
	held.stage = spawning
	return true
}

// keep leaves a preparation's lock where a withdrawal finds it. It answers
// false once the start no longer holds the gate.
func (s *Client) keep(held *claim, lock *os.File) bool {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.claim != held {
		return false
	}
	held.lock = lock
	return true
}

// settleStartHeld withdraws a start that has spawned nothing, or waits a
// bounded time for one that is spawning to register what it started. It is
// entered and left with mutex held, and reports false when a spawn is still
// under way.
func (s *Client) settleStartHeld() bool {
	held := s.claim
	switch {
	case held == nil || held.stage == configuring:
		return true
	case held.stage == preparing:
		held.withdraw()
		s.releaseHeld(held)
		// Nothing of it is spawned and its preparation may not return for long:
		// what comes next does not wait for its lock.
		if lock := held.lock; lock != nil {
			s.mutex.Unlock()
			defer s.mutex.Lock()
			_ = lock.Close()
		}
		return true
	}
	s.mutex.Unlock()
	defer s.mutex.Lock()
	select {
	case <-held.released:
		return true
	default:
	}
	select {
	case <-held.released:
		return true
	case <-s.system.after(s.limits.register):
		return false
	}
}
