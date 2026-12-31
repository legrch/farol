// Package authority owns the holds that the desktop keeps by name: each takes
// the connector's slot as a check does, belongs to the connection that asked and
// ends with it. The change of the authority itself is app/capabilities/authority.
//
// names guards the holds, and is let go before one of them is given back. No
// lock of another owner is taken under it but the slot's own.
package authority

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Status is what became of one command.
type Status = connector.RecordStatus

// The codes of the answers, as the desktop has always spelled them.
const (
	codeTransition = "AUTHORITY_CHANGE_IN_PROGRESS"
	codeRunning    = "CONNECTOR_ALREADY_RUNNING"
)

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock() {
	g <- struct{}{}
}

func (g gate) unlock() {
	<-g
}

// Dependencies are the owners around a hold.
type Dependencies struct {
	Desktop capability.Admissions
	// Slot is the connector's one task as a check holds it.
	Slot capability.CheckSlot
	// NewID names a hold.
	NewID func() string
	// AfterFunc is the context function of that name, injected because this layer
	// may not reach it. It ends a hold with its connection.
	AfterFunc func(context.Context, func()) (stop func() bool)
}

// Service is the one owner of the holds by name.
type Service struct {
	deps Dependencies
	// names guards the holds given out by name.
	names gate
	named map[string]*named
}

// New composes the owner. Nothing is read or written.
func New(deps Dependencies) *Service {
	return &Service{deps: deps, names: make(gate, 1), named: map[string]*named{}}
}

// named is one hold that the desktop keeps by its name. It belongs to the
// connection that took it: only that connection gives it back, and it ends with the
// connection.
type named struct {
	// connection is closed where the connection that took it ends. The transport
	// serves every request of one connection under the same one.
	connection <-chan struct{}
	release    func()
	// forget ends the watch over the connection.
	forget func() bool
}

// keep names a hold taken for a connection. One that is over by now gives it back
// at once.
func (s *Service) keep(connection context.Context, id string, release func()) {
	taken := &named{connection: connection.Done(), release: release}
	s.names.lock()
	defer s.names.unlock()
	s.named[id] = taken
	taken.forget = s.deps.AfterFunc(connection, func() { s.end(id, taken.connection) })
}

func (s *Service) end(id string, connection <-chan struct{}) {
	s.names.lock()
	taken := s.named[id]
	if taken == nil || taken.connection != connection {
		s.names.unlock()
		return
	}
	delete(s.named, id)
	s.names.unlock()
	taken.forget()
	taken.release()
}
