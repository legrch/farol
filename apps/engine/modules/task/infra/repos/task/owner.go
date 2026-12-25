// Package task owns one coding task's lifecycle publication through its existing
// durable Journal. It issues no grants and owns no provider/process engine.
package task

import (
	"context"
	"sync"
	"sync/atomic"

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

// Owner has one backend/profile lifetime and one TaskID. All writers of this
// Task's journal must go through this object. No active state is restored merely
// by construction, Read, Lookup or a provider observation after restart.
type Owner struct {
	store       repo.AdmissionJournal
	taskID      string
	write       sync.Mutex
	gate        sync.Mutex
	binding     task.AdmissionBinding
	state       gateState
	issued      bool
	version     uint64
	closedEpoch uint64
	// seen is the published copy of binding and closedEpoch, for the one reader
	// that must not wait for the gate.
	seen atomic.Pointer[standing]
}

type standing struct {
	binding     task.AdmissionBinding
	closedEpoch uint64
}

// change takes the gate for a writer of binding or closedEpoch. Its release
// republishes both before the gate is free again.
func (o *Owner) change() (release func()) {
	o.gate.Lock()
	return func() {
		o.seen.Store(&standing{o.binding, o.closedEpoch})
		o.gate.Unlock()
	}
}

type Route struct {
	owner   *Owner
	binding task.AdmissionBinding
}

var _ repo.SelectedJournal = (*Route)(nil)
var _ repo.StopJournal = (*Route)(nil)

func New(store repo.AdmissionJournal, taskID string) (*Owner, error) {
	if store == nil {
		return nil, task.ErrUnavailable
	}
	if !task.ID(taskID) {
		return nil, task.ErrInvalid
	}
	return &Owner{store: store, taskID: taskID}, nil
}

// Select is trusted composition. It changes no lifecycle/admission state. A new
// turn must carry a strictly newer existing task-admission epoch, never a caller
// fabricated generation. Reusing any closed/revoked epoch is prohibited.
func (o *Owner) Select(b task.CurrentBinding) (*Route, error) {
	binding := task.AdmissionBinding{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID}
	if o == nil || !binding.Valid() || binding.TaskID != o.taskID {
		return nil, task.ErrIdentity
	}
	return &Route{o, binding}, nil
}
func (r *Route) Selection() task.CurrentBinding {
	b := r.binding
	return task.CurrentBinding{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID}
}
func (r *Route) WithCurrent(ctx context.Context, inspect func(*task.CurrentBinding) error) error {
	if r == nil || r.owner == nil || inspect == nil {
		return task.ErrUnavailable
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	o := r.owner
	o.gate.Lock()
	defer o.gate.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if o.state == unavailable {
		return task.ErrUnavailable
	}
	if o.state != active {
		return inspect(nil)
	}
	if o.binding != r.binding {
		return task.ErrIdentity
	}
	// Another task's operation may have fenced the shared journal since.
	if o.store.Fenced() {
		return task.ErrUnavailable
	}
	b := r.Selection()
	return inspect(&b)
}

// Fence performs no IO. It invalidates an in-flight publication token as well
// as an already positive projection. An old route cannot fence a newer turn.
func (r *Route) Fence() {
	o := r.owner
	defer o.change()()
	if o.binding != (task.AdmissionBinding{}) && o.binding != r.binding {
		return
	}
	o.binding = r.binding
	if o.version != ^uint64(0) {
		o.version++
	}
	o.issued = false
	o.state = unavailable
	if r.binding.TaskEpoch > o.closedEpoch {
		o.closedEpoch = r.binding.TaskEpoch
	}
}

// Sendable takes no lock and does no IO: a wait here would let the parent be
// withdrawn or the journal fenced after both were last asked. It reads what the
// last writer published, which only irreversible changes move, so a write in
// flight does not refuse. The journal's flag is read last.
func (r *Route) Sendable(action task.Action) error {
	seen := r.owner.seen.Load()
	if seen == nil || seen.binding != r.binding {
		return task.ErrUnavailable
	}
	// An admitted cancellation is sent over its own fenced or revoked turn:
	// withheld, it stays pending while the provider keeps running. A delivery
	// hands on the result of a turn that ending already closed.
	if action != task.Cancel && action != task.Deliver && r.binding.TaskEpoch <= seen.closedEpoch {
		return task.ErrState
	}
	if r.owner.store.Fenced() {
		return task.ErrUnavailable
	}
	return nil
}
func (r *Route) begin(launch, revoke, requireActive bool) (uint64, error) {
	o := r.owner
	defer o.change()()
	if o.version == ^uint64(0) {
		o.state = unavailable
		o.issued = false
		return 0, task.ErrUnavailable
	}
	if requireActive && (o.state != active || !o.issued) {
		return 0, task.ErrState
	}
	if launch {
		if r.binding.TaskEpoch <= o.closedEpoch || (o.binding != (task.AdmissionBinding{}) && r.binding.TaskEpoch <= o.binding.TaskEpoch) {
			return 0, task.ErrState
		}
		o.binding = r.binding
		o.issued = false
	} else if o.binding != (task.AdmissionBinding{}) && o.binding != r.binding {
		return 0, task.ErrIdentity
	} else if o.binding == (task.AdmissionBinding{}) {
		o.binding = r.binding // Retained observation still cannot issue admission.
	}
	o.version++
	o.state = unavailable // Release the gate BEFORE durable IO.
	if revoke {
		o.issued = false
		if r.binding.TaskEpoch > o.closedEpoch {
			o.closedEpoch = r.binding.TaskEpoch
		}
	}
	return o.version, nil
}

// unbegun gives the gate back to the turn before a launch that was not stored. A fence
// that came meanwhile stands.
func (r *Route) unbegun(version uint64, before task.AdmissionBinding) {
	o := r.owner
	defer o.change()()
	if o.version != version || o.binding != r.binding {
		return
	}
	o.binding, o.issued, o.state = before, false, closed
	if before == (task.AdmissionBinding{}) {
		o.state = absent
	}
}
func (r *Route) published(version uint64, state task.AdmissionState, launch bool) bool {
	o := r.owner
	defer o.change()()
	if o.version != version || o.binding != r.binding || (state == task.AdmissionActive && r.binding.TaskEpoch <= o.closedEpoch) {
		return false
	}
	if state == task.AdmissionActive && r.binding.TaskEpoch > o.closedEpoch {
		if launch {
			o.issued = true
		}
		if o.issued {
			o.state = active
			return true
		}
	}
	o.issued = false
	o.state = closed
	if state != task.AdmissionActive && r.binding.TaskEpoch > o.closedEpoch {
		o.closedEpoch = r.binding.TaskEpoch
	}
	return true
}
func (r *Route) operation(ctx context.Context, id string) (*repo.Operation, error) {
	op, err := r.owner.store.Lookup(ctx, id)
	if err != nil {
		r.Fence()
		return nil, task.ErrUnknown
	}
	if op != nil && (op.Intent.TaskID != r.owner.taskID || op.Intent.Admission != r.binding) {
		return nil, task.ErrIdentity
	}
	return op, nil
}
func (r *Route) Lookup(ctx context.Context, id string) (*repo.Operation, error) {
	return r.operation(ctx, id)
}
func (r *Route) Read(ctx context.Context, id string) (*repo.Snapshot, error) {
	if id != r.owner.taskID {
		return nil, task.ErrIdentity
	}
	out, err := r.owner.store.Read(ctx, id)
	if err != nil {
		r.Fence()
		return nil, err
	}
	return out, nil // Never refresh/activate a positive projection from a read.
}
