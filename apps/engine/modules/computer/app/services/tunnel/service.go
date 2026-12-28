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

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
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

func (g gate) lock()   { g <- struct{}{} }
func (g gate) unlock() { <-g }

// JudgedCommand names who judges what the desktop asks, nil for nobody.
type JudgedCommand struct{ By capability.TunnelJudge }

// JudgedResult says that the judge is asked from now on.
type JudgedResult struct{}

// Judged names who judges what the desktop asks. Until then, and where there is
// none, a choice of a client and a health check are refused.
func (s *Service) Judged(_ context.Context, command JudgedCommand) (*JudgedResult, error) {
	s.mutex.lock()
	defer s.mutex.unlock()
	s.judge = command.By
	return &JudgedResult{}, nil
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
