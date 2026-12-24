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
	"github.com/legrch/farol/modules/computer/domain"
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
	// Report, when set, receives the lifecycle diagnostics. It is called with
	// no lock of the supervisor held and must not block or call back.
	Report func(client.TunnelReport)
}

// system is what the supervisor asks of the host, so that tests can answer it.
type system struct {
	spawn  func([]string, command) (*process, error)
	signal func(pid int, signal syscall.Signal) error
	now    func() time.Time
	after  func(time.Duration) <-chan time.Time
	ready  func(ctx context.Context, url string) bool
	health func(ctx context.Context, base string) *domain.ConnectionHealthSnapshot
	// run is a one-shot command of the client.
	run func(context.Context, command) (launched bool, err error)
}

type limits struct {
	grace, kill time.Duration // Stop: after TERM, after KILL.
	startup     time.Duration // Both waits when a start never published health.
	poll        time.Duration // Between readiness observations.
	probe       time.Duration // Between questions whether a group is gone.
	register    time.Duration // Stop: for a spawn under way.
	held        time.Duration // Start: for an earlier client to let the lock go.
	configure   time.Duration
	doctor      time.Duration
}

// Supervisor owns at most one tunnel-client. What may change that passes one
// gate, the claim: it is free, configuring, preparing a start or spawning it.
// Beside it, a tunnel is owned (current), a start is unresolved (uncertain), a
// configuration is (unconfigured) or a Stop ended unknown (unstopped).
//
// Lock order: stopping, a run's ending, then mutex. mutex is never held across IO or a
// call, and no ending is taken while it is held. The claim is not a lock:
// nothing waits for it, save Stop for a spawn, and never with mutex held.
type Supervisor struct {
	config Config
	system system
	limits limits

	// stopping orders the public Stops, so that none signals after one that
	// ended unknown.
	stopping sync.Mutex

	mutex        sync.Mutex
	claim        *claim
	current      *run
	uncertain    *client.TunnelStarted
	unconfigured bool
	unstopped    bool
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
	exit             *client.TunnelExit
	health, instance string
	// lost says that the anchor was not seen to hold the group any more. Such
	// a run stops counting as running once its group is gone; an exit of the
	// client alone leaves it running until Stop.
	lost bool
	life lifetime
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
	return supervisor(config), nil
}

// supervisor is one over config as it stands, with the host and the bounds of
// the product.
func supervisor(config Config) *Supervisor {
	return &Supervisor{
		config: config,
		system: system{
			spawn: spawn, signal: syscall.Kill, now: time.Now, after: time.After,
			ready: probeReady, health: readHealth, run: runCommand,
		},
		limits: limits{
			grace: 500 * time.Millisecond, kill: time.Second, startup: time.Second,
			poll: 50 * time.Millisecond, probe: 10 * time.Millisecond, register: time.Second, held: 5 * time.Second,
			configure: 15 * time.Second, doctor: time.Minute,
		},
	}
}

func (s *Supervisor) State() client.TunnelState {
	s.mutex.Lock()
	current := s.current
	state := client.TunnelState{Running: s.uncertain != nil, Unresolved: s.uncertain != nil || s.unconfigured || s.unstopped}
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

// Health reads the tunnel's own report once. The first instance it names is
// kept for the life of this tunnel, for diagnostics only.
func (s *Supervisor) Health(ctx context.Context) *client.TunnelHealth {
	current, base := s.endpoint()
	if current == nil || s.State().Unresolved {
		return nil
	}
	snapshot := s.system.health(ctx, base)
	again, same := s.endpoint()
	if again != current || same != base || s.State().Unresolved {
		return nil
	}
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if snapshot != nil && current.instance == "" {
		current.instance = snapshot.RuntimeInstanceID
	}
	if current.instance == "" {
		return nil
	}
	return &client.TunnelHealth{RuntimeGeneration: current.generation, ExpectedInstanceID: current.instance, Snapshot: snapshot}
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
	said := false
	select {
	case exit = <-r.process.reports:
		said = true
	case <-r.process.ended:
		// The report, if there was one, was sent before ended closed.
		select {
		case exit = <-r.process.reports:
			said = true
		default:
		}
	}
	s.mutex.Lock()
	r.exit, r.lost = &exit, !exit.Exited
	s.mutex.Unlock()
	s.reportClient(r, said, exit)
	close(r.observed)
	s.end(r, s.limits.grace, s.limits.kill)
}

// forget drops a run whose group is proven gone.
func (s *Supervisor) forget(r *run) {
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
