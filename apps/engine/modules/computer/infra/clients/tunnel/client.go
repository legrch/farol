//go:build unix

// Package tunnel runs the tunnel-client of the secure connector: one process
// at most, in its own process group.
//
// The group's leader is not the client but an anchor, a small process of our
// own (Anchor) that ignores TERM and stays until it is killed. While the anchor
// is not reaped its group number cannot belong to anyone else, so the group can
// still be signalled after the client exited; a number read from a file is
// never signalled. The anchor kills its group when the pipe it was started with
// closes, so the tunnel does not outlive this process.
//
// A group is ended with TERM, a grace period and KILL, and counts as ended only
// when the system answers that it does not exist. Everything else stays
// unknown, and an unknown start or configuration forbids another one.
//
// A client of a backend that was killed may still run for a moment, so each
// client inherits a lock that the next start must take first.
//
// Before the client is run at all, its executable is verified against the
// selected digest. The key reaches it only as a file: reference.
package tunnel

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/executable"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/health"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/place"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/process"
)

var errOptions = failure.New(failure.Refused, "CONNECTOR_RUNTIME_OPTIONS_INVALID")

// Config is trusted host input only.
type Config struct {
	// Root is the connector's private directory; Home and Temp are what the
	// client is given as HOME and TMPDIR. All absolute.
	Root string
	Home string
	Temp string
	// Anchor is the command that runs Anchor: an absolute executable and the
	// arguments that select that mode. The client command is appended.
	Anchor []string
	// Readiness bounds the wait for a ready tunnel, from 100ms to 30s; zero
	// means 10s.
	Readiness time.Duration
	// Report, when set, receives the lifecycle diagnostics. It is called with
	// no lock of the supervisor held and must not block or call back.
	Report func(tunnel.Report)
}

// system is what the supervisor asks of the host, so that tests can answer it.
type system struct {
	spawn  func([]string, process.Command) (*process.Process, error)
	signal func(pid int, signal syscall.Signal) error
	now    func() time.Time
	after  func(time.Duration) <-chan time.Time
	ready  func(ctx context.Context, url string) bool
	health func(ctx context.Context, base string) *connection.Sample
	// run is a one-shot command of the client.
	run func(context.Context, process.Command) (launched bool, err error)
}

type limits struct {
	grace     time.Duration
	kill      time.Duration // Stop: after TERM, after KILL.
	startup   time.Duration // Both waits when a start never published health.
	poll      time.Duration // Between readiness observations.
	probe     time.Duration // Between questions whether a group is gone.
	register  time.Duration // Stop: for a spawn under way.
	held      time.Duration // Start: for an earlier client to let the lock go.
	configure time.Duration
	doctor    time.Duration
}

// Client owns at most one tunnel-client. What may change that passes one
// gate, the claim: it is free, configuring, preparing a start or spawning it.
// Beside it, a tunnel is owned (current), a start is unresolved (uncertain), a
// configuration is (unconfigured) or a Stop ended unknown (unstopped).
//
// Lock order: stopping, a run's ending, then mutex. mutex is never held across IO or a
// call, and no ending is taken while it is held. The claim is not a lock:
// nothing waits for it, save Stop for a spawn, and never with mutex held.
type Client struct {
	config Config
	system system
	limits limits

	// stopping orders the public Stops, so that none signals after one that
	// ended unknown.
	stopping sync.Mutex

	mutex        sync.Mutex
	claim        *claim
	current      *run
	uncertain    *clientport.TunnelStarted
	unconfigured bool
	unstopped    bool
}

var _ clientport.Tunnel = (*Client)(nil)

// run is one started group, kept until it is proven gone and released.
type run struct {
	process    *process.Process
	generation string
	observed   chan struct{} // Closed once exit is set.
	watched    chan struct{} // Closed once the end that follows it returned.

	ending sync.Mutex // One end at a time; guards reaped.
	reaped bool
	gone   atomic.Bool

	// Guarded by Supervisor.mutex.
	exit     *tunnel.Exit
	health   string
	instance string
	// lost says that the anchor was not seen to hold the group any more. Such
	// a run stops counting as running once its group is gone; an exit of the
	// client alone leaves it running until Stop.
	lost bool
	life lifetime
}

func New(config Config) (*Client, error) {
	if !executable.Absolute(config.Root) || !executable.Absolute(config.Home) || !executable.Absolute(config.Temp) ||
		len(config.Anchor) == 0 || !executable.Absolute(config.Anchor[0]) ||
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
func supervisor(config Config) *Client {
	return &Client{
		config: config,
		system: system{
			spawn:  process.Spawn,
			signal: syscall.Kill,
			now:    time.Now,
			after:  time.After,
			ready:  health.ProbeReady,
			health: health.Read,
			run:    process.RunCommand,
		},
		limits: limits{
			grace:     500 * time.Millisecond,
			kill:      time.Second,
			startup:   time.Second,
			poll:      50 * time.Millisecond,
			probe:     10 * time.Millisecond,
			register:  time.Second,
			held:      5 * time.Second,
			configure: 15 * time.Second,
			doctor:    time.Minute,
		},
	}
}

// command runs program in the private root with nothing inherited from this
// process.
func (s *Client) command(program string, arguments []string, timeout time.Duration) process.Command {
	return process.Command{
		Path:      program,
		Arguments: arguments,
		Directory: s.config.Root,
		Timeout:   timeout,
		Environment: []string{
			"PATH=" + filepath.Dir(program) + ":" + executable.SafePath,
			"HOME=" + s.config.Home,
			"TMPDIR=" + s.config.Temp,
			"TUNNEL_CLIENT_STATE_DIR=" + place.StateRoot(s.config.Root),
			"NO_COLOR=1",
			"TERM=dumb",
			"LANG=en_US.UTF-8",
			"LC_ALL=en_US.UTF-8",
		},
	}
}

// endpoint is the locator of a ready tunnel whose client has not ended.
func (s *Client) endpoint() (*run, string) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.current == nil || s.current.health == "" || s.current.exit != nil || s.current.gone.Load() {
		return nil, ""
	}
	return s.current, s.current.health
}

// proven asks once more whether a reaped group is gone. It never signals.
func (s *Client) proven(r *run) bool {
	if r.gone.Load() {
		return true
	}
	if !r.ending.TryLock() {
		return false
	}
	defer r.ending.Unlock()
	if r.reaped && errors.Is(s.system.signal(-r.process.Group, 0), syscall.ESRCH) {
		r.gone.Store(true)
	}
	return r.gone.Load()
}

// watch records what is observed about the client, then ends its group: a
// client that ended must not leave its group alive.
func (s *Client) watch(r *run) {
	defer close(r.watched)
	var exit tunnel.Exit
	said := false
	select {
	case exit = <-r.process.Reports:
		said = true
	case <-r.process.Ended:
		// The report, if there was one, was sent before ended closed.
		select {
		case exit = <-r.process.Reports:
			said = true
		default:
		}
	}
	s.mutex.Lock()
	r.exit, r.lost = &exit, !exit.Exited
	// A waiting start may begin its cleanup as soon as the end is known.
	phase := r.life.phase
	s.mutex.Unlock()
	s.reportClient(r, phase, said, exit)
	close(r.observed)
	s.end(r, s.limits.grace, s.limits.kill)
}

// forget drops a run whose group is proven gone.
func (s *Client) forget(r *run) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.current == r {
		s.current = nil
	}
}

func detached(exit *tunnel.Exit) *tunnel.Exit {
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
