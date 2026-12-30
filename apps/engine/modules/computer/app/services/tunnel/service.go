// Package tunnel owns the connector's tunnel client of this process: the one
// owner of its host, the longer calls and the reports that come back through a
// queue, the owner's health check, and Client, through which a start in this
// process runs the tunnel.
//
// The commands and queries read the client and probe a file. They configure,
// start and stop none: the connector's owner does, through Client.
//
// A refused answer says that the call changed nothing. An unknown one says that
// it may have.
package tunnel

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

const (
	withdrawn = "CONNECTOR_ADMISSION_WITHDRAWN"
	unusable  = "CONNECTOR_RUNTIME_OPTIONS_INVALID"
	unjudged  = "SETTINGS_UNAVAILABLE"
)

// Host is where the desktop keeps the connector: its private root and what the
// client is given as HOME and TMPDIR.
type Host struct{ Root, Home, Temp string }

// Build makes the one tunnel owner of a backend.
type Build func(Host, func(tunnel.Report)) (client.Tunnel, error)

// Service holds one backend's tunnel owner.
type Service struct {
	build  Build
	queue  *queue
	stop   context.Context
	cancel context.CancelFunc

	mutex gate
	owner client.Tunnel
	host  Host
	judge capability.TunnelJudge
	// stops counts the Stops received.
	stops  uint64
	number uint64
	shut   bool
	// jobs counts the longer calls under way. idle is made by a close that waits
	// for them, and closed by the last.
	jobs int
	idle chan struct{}

	// snapshots orders the states answered: a higher revision is a later one.
	// It is taken before mutex.
	snapshots gate
	revision  uint64
}

// New serves the owner build makes once the desktop names its host. Timers bound
// the wait for the next item of the queue.
func New(build Build, timers client.Timers) *Service {
	stop, cancel := context.WithCancel(context.Background())
	return &Service{build: build, queue: newQueue(timers), stop: stop, cancel: cancel,
		mutex: make(gate, 1), snapshots: make(gate, 1)}
}

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock() { g <- struct{}{} }

func (g gate) unlock() { <-g }

// use answers the owner of this host, and builds it for the first one. It is
// the owner the desktop's calls reach, so a backend never has two tunnels.
func (s *Service) use(host Host) (client.Tunnel, string) {
	s.mutex.lock()
	defer s.mutex.unlock()
	if s.shut {
		return nil, withdrawn
	}
	if s.owner == nil {
		owner, err := s.build(host, s.reported)
		if err != nil {
			return nil, unusable
		}
		s.owner, s.host = owner, host
	}
	if s.host != host {
		return nil, unusable
	}
	return s.owner, ""
}

// Judge names who judges what the desktop asks, nil for nobody. Until then,
// and where there is none, a choice of a client and a health check are refused.
func Judge(s *Service, by capability.TunnelJudge) {
	s.mutex.lock()
	defer s.mutex.unlock()
	s.judge = by
}

func (s *Service) judged() capability.TunnelJudge {
	s.mutex.lock()
	defer s.mutex.unlock()
	return s.judge
}

// held is the owner, nil before one is built and where there is no service.
func (s *Service) held() client.Tunnel {
	if s == nil {
		return nil
	}
	s.mutex.lock()
	defer s.mutex.unlock()
	return s.owner
}

func (s *Service) reported(report tunnel.Report) { s.queue.push(item{report: &report}) }

// Snapshot is one state of the tunnel. Of two the higher Revision is the later
// one, and Stops counts the Stops received before it.
type Snapshot struct {
	tunnel.State
	Stops, Revision uint64
}

// snapshot is the state of the owner there is now. A caller that waited may not
// bring the one it saw before: its older state would get the newer number.
func (s *Service) snapshot() Snapshot {
	s.snapshots.lock()
	defer s.snapshots.unlock()
	s.revision++
	// The count first: a state read after a Stop must not carry an older one.
	s.mutex.lock()
	state, owner := Snapshot{Stops: s.stops, Revision: s.revision}, s.owner
	s.mutex.unlock()
	if owner != nil {
		state.State = owner.State()
	}
	return state
}

// sampled reads one probe of the runtime the caller supervises. The probe asked
// whatever runs now: another generation than the one sampled is never ready for
// it.
func sampled(state Snapshot, runtime string, ready bool) (bool, connector.Verdict) {
	if running := state.RuntimeGeneration; running != "" && running != runtime {
		ready = false
	}
	return ready, connector.TransportVerdict(seen(state), runtime, ready)
}

func seen(state Snapshot) *connector.TunnelObservation {
	return connector.ObserveTunnel(state.RuntimeGeneration, state.Exit != nil, state.Exit != nil && state.Exit.Exited)
}
