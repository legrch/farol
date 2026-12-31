// Package admission owns the state of one coding task's admission: its lifecycle
// publication through the task's existing durable Journal. It issues no grants and
// owns no provider/process engine.
package admission

import (
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type gateState uint8

const (
	absent gateState = iota
	unavailable
	active
	closed
)

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock() {
	g <- struct{}{}
}

func (g gate) unlock() {
	<-g
}

// Capability has one backend/profile lifetime and one TaskID. All writers of this
// Task's journal must go through this object. No active state is restored merely
// by construction, Read, Lookup or a provider observation after restart.
type Capability struct {
	store       repo.AdmissionJournal
	taskID      string
	write       gate
	gate        gate
	binding     task.AdmissionBinding
	state       gateState
	issued      bool
	version     uint64
	closedEpoch uint64
	// seen is the published copy of binding and closedEpoch, for the one reader
	// that must not wait for the gate.
	seen *standing
	// view guards seen alone. It is held only to store or to load that pointer:
	// never over the journal, over another call, or while anything is waited for.
	view gate
}

type standing struct {
	binding     task.AdmissionBinding
	closedEpoch uint64
}

// change takes the gate for a writer of binding or closedEpoch. Its release
// republishes both before the gate is free again.
func (o *Capability) change() (release func()) {
	o.gate.lock()
	return func() {
		next := &standing{o.binding, o.closedEpoch}
		o.view.lock()
		o.seen = next
		o.view.unlock()
		o.gate.unlock()
	}
}

func New(journal repo.AdmissionJournal, taskID string) (*Capability, error) {
	if journal == nil {
		return nil, task.ErrUnavailable
	}
	if !task.ID(taskID) {
		return nil, task.ErrInvalid
	}
	return &Capability{store: journal, taskID: taskID, write: make(gate, 1), gate: make(gate, 1), view: make(gate, 1)}, nil
}
