// Package admission owns the state of one coding task's admission: its lifecycle
// publication through the task's existing durable Journal. It issues no grants and
// owns no provider/process engine.
package admission

import (
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type gateState uint8

const (
	absent gateState = iota
	unavailable
	active
	closed
)

// Capability has one backend/profile lifetime and one TaskID. All writers of this
// Task's journal must go through this object. No active state is restored merely
// by construction, FindTask, FindOperation or a provider observation after restart.
type Capability struct {
	store       repoport.AdmissionJournal
	taskID      string
	write       gate.Lock
	gate        gate.Lock
	binding     task.AdmissionBinding
	state       gateState
	issued      bool
	version     uint64
	closedEpoch uint64
	// seen is the published copy of binding and closedEpoch, for the one reader
	// that must not wait: not for the gate and not for a writer that publishes.
	seen clientport.AdmissionStanding
}

// change takes the gate for a writer of binding or closedEpoch. Its release
// republishes both before the gate is free again.
func (o *Capability) change() (release func()) {
	o.gate.Lock()
	return func() {
		o.seen.Store(&task.Standing{
			Binding:     o.binding,
			ClosedEpoch: o.closedEpoch,
		})
		o.gate.Unlock()
	}
}

// New makes the owner of one task. seen is an empty cell of this owner alone.
func New(journal repoport.AdmissionJournal, taskID string, seen clientport.AdmissionStanding) (*Capability, error) {
	if journal == nil || seen == nil {
		return nil, domain.ErrUnavailable
	}
	if !task.ID(taskID) {
		return nil, domain.ErrInvalid
	}
	return &Capability{
		store:  journal,
		taskID: taskID,
		write:  gate.New(),
		gate:   gate.New(),
		seen:   seen,
	}, nil
}
