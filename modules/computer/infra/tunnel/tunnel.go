//go:build unix

package tunnel

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/legrch/farol/modules/computer/app/ports/client"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

var errOptions = failure.New(failure.Refused, "CONNECTOR_RUNTIME_OPTIONS_INVALID")

// Config is trusted host input only.
type Config struct {
	// Root is the connector's private directory; Home and Temp are what the
	// client is given as HOME and TMPDIR. All absolute.
	Root, Home, Temp string
	// Anchor is the command that runs Anchor: an absolute executable and the
	// arguments that select that mode. The client command is appended.
	Anchor []string
	// Readiness bounds the wait for a ready tunnel, from 100ms to 30s; zero
	// means 10s.
	Readiness time.Duration
	// Recheck, when set, re-confirms the resources the client's MCP command
	// runs from, before a configuration and before a start.
	Recheck func(context.Context) error
}

// system is what the supervisor asks of the host, so that tests can answer it.
type system struct {
	spawn  func([]string, command) (*process, error)
	signal func(pid int, signal syscall.Signal) error
	now    func() time.Time
	after  func(time.Duration) <-chan time.Time
	ready  func(ctx context.Context, url string) bool
}

type limits struct {
	grace, kill time.Duration // Stop: after TERM, after KILL.
	startup     time.Duration // Both waits when a start never published health.
	poll        time.Duration // Between readiness observations.
	probe       time.Duration // Between questions whether a group is gone.
}

// Supervisor owns at most one tunnel-client. It takes launching before mutex
// and a run's ending before mutex, and never holds mutex across IO or a call.
type Supervisor struct {
	config Config
	system system
	limits limits
	// launching covers one start up to its registration; Stop waits for it.
	launching sync.Mutex

	mutex     sync.Mutex
	current   *run
	uncertain *client.TunnelStarted
}

var _ client.Tunnel = (*Supervisor)(nil)

// run is one started group, kept until it is proven gone and released.
type run struct {
	process    *process
	generation string
	observed   chan struct{} // Closed once exit is set.
	watched    chan struct{} // Closed once the end that follows it returned.

	ending sync.Mutex // One end at a time; guards reaped.
	reaped bool
	gone   atomic.Bool

	// Guarded by Supervisor.mutex.
	exit   *client.TunnelExit
	health string
	// lost says that the anchor was not seen to hold the group any more. Such
	// a run stops counting as running once its group is gone; an exit of the
	// client alone leaves it running until Stop.
	lost bool
}

func New(config Config) (*Supervisor, error) {
	if !absolute(config.Root) || !absolute(config.Home) || !absolute(config.Temp) ||
		len(config.Anchor) == 0 || !absolute(config.Anchor[0]) ||
		(config.Readiness != 0 && (config.Readiness < 100*time.Millisecond || config.Readiness > 30*time.Second)) {
		return nil, errOptions
	}
	if config.Readiness == 0 {
		config.Readiness = 10 * time.Second
	}
	config.Anchor = slices.Clone(config.Anchor)
	return &Supervisor{
		config: config,
		system: system{spawn: spawn, signal: syscall.Kill, now: time.Now, after: time.After, ready: probeReady},
		limits: limits{
			grace: 500 * time.Millisecond, kill: time.Second, startup: time.Second,
			poll: 50 * time.Millisecond, probe: 10 * time.Millisecond,
		},
	}, nil
}

func (s *Supervisor) State() client.TunnelState {
	s.mutex.Lock()
	current := s.current
	state := client.TunnelState{Running: s.uncertain != nil, Unresolved: s.uncertain != nil}
	lost := false
	if current != nil {
		state.RuntimeGeneration, state.Exit, lost = current.generation, detached(current.exit), current.lost
	}
	s.mutex.Unlock()
	if current != nil && (!lost || !s.proven(current)) {
		state.Running = true
	}
	return state
}

// Ready probes the endpoint observed for this exact client, and answers false
// once anything about it changed.
func (s *Supervisor) Ready(ctx context.Context) bool {
	current, base := s.endpoint()
	if current == nil || !s.system.ready(ctx, base+"/readyz") {
		return false
	}
	again, same := s.endpoint()
	return again == current && same == base
}

// endpoint is the locator of a ready tunnel whose client has not ended.
func (s *Supervisor) endpoint() (*run, string) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.current == nil || s.current.health == "" || s.current.exit != nil || s.current.gone.Load() {
		return nil, ""
	}
	return s.current, s.current.health
}

// proven asks once more whether a reaped group is gone. It never signals.
func (s *Supervisor) proven(r *run) bool {
	if r.gone.Load() {
		return true
	}
	if !r.ending.TryLock() {
		return false
	}
	defer r.ending.Unlock()
	if r.reaped && errors.Is(s.system.signal(-r.process.group, 0), syscall.ESRCH) {
		r.gone.Store(true)
	}
	return r.gone.Load()
}

// watch records what is observed about the client, then ends its group: a
// client that ended must not leave its group alive.
func (s *Supervisor) watch(r *run) {
	defer close(r.watched)
	var exit client.TunnelExit
	select {
	case exit = <-r.process.reports:
	case <-r.process.ended:
		// The report, if there was one, was sent before ended closed.
		select {
		case exit = <-r.process.reports:
		default:
		}
	}
	s.mutex.Lock()
	r.exit, r.lost = &exit, !exit.Exited
	s.mutex.Unlock()
	close(r.observed)
	s.end(r, s.limits.grace, s.limits.kill)
}

// release forgets a run whose group is proven gone.
func (s *Supervisor) release(r *run) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.current == r {
		s.current = nil
	}
}

func detached(exit *client.TunnelExit) *client.TunnelExit {
	if exit == nil {
		return nil
	}
	copy := *exit
	if exit.Code != nil {
		code := *exit.Code
		copy.Code = &code
	}
	return &copy
}

func nonce() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(value[:]), nil
}
