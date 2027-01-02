package admission

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type Route struct {
	owner   *Capability
	binding task.AdmissionBinding
}

var _ capabilityport.SelectedJournal = (*Route)(nil)

func (r *Route) Selection() task.CurrentBinding {
	return r.binding.Current()
}

func (r *Route) WithCurrent(ctx context.Context, inspect func(*task.CurrentBinding) error) error {
	if r == nil || r.owner == nil || inspect == nil {
		return domain.ErrUnavailable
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
		return domain.ErrUnavailable
	}
	if o.state != active {
		return inspect(nil)
	}
	if o.binding != r.binding {
		return domain.ErrIdentity
	}
	// Another task's operation may have fenced the shared journal since.
	if o.store.IsFenced() {
		return domain.ErrUnavailable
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

// Sendable waits for nothing and does no IO: a wait here would let the parent be
// withdrawn or the journal fenced after both were last asked. It reads what the
// last writer published, which only irreversible changes move, so a write in
// flight does not refuse. The journal's flag is read last.
func (r *Route) Sendable(action task.Action) error {
	seen := r.owner.seen.FindStanding()
	if seen == nil || seen.Binding != r.binding {
		return domain.ErrUnavailable
	}
	// An admitted cancellation is sent over its own fenced or revoked turn:
	// withheld, it stays pending while the provider keeps running. A delivery
	// hands on the result of a turn that ending already closed.
	if action != task.Cancel && action != task.Deliver && r.binding.TaskEpoch <= seen.ClosedEpoch {
		return domain.ErrState
	}
	if r.owner.store.IsFenced() {
		return domain.ErrUnavailable
	}
	return nil
}

func (r *Route) begin(launch, revoke, requireActive bool) (uint64, error) {
	o := r.owner
	defer o.change()()
	if o.version == ^uint64(0) {
		o.state = unavailable
		o.issued = false
		return 0, domain.ErrUnavailable
	}
	if requireActive && (o.state != active || !o.issued) {
		return 0, domain.ErrState
	}
	if launch {
		if r.binding.TaskEpoch <= o.closedEpoch || (o.binding != (task.AdmissionBinding{}) && r.binding.TaskEpoch <= o.binding.TaskEpoch) {
			return 0, domain.ErrState
		}
		o.binding = r.binding
		o.issued = false
	} else if o.binding != (task.AdmissionBinding{}) && o.binding != r.binding {
		return 0, domain.ErrIdentity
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

func (r *Route) operation(ctx context.Context, id string) (*repoport.OperationRecord, error) {
	op, err := r.owner.store.FindOperation(ctx, id)
	if err != nil {
		r.Fence()
		return nil, domain.ErrUnknown
	}
	if op != nil && (op.Intent.TaskID != r.owner.taskID || op.Intent.Admission != r.binding) {
		return nil, domain.ErrIdentity
	}
	return op, nil
}

func (r *Route) FindOperation(ctx context.Context, id string) (*repoport.OperationRecord, error) {
	return r.operation(ctx, id)
}

func (r *Route) FindTask(ctx context.Context, id string) (*repoport.Snapshot, error) {
	if id != r.owner.taskID {
		return nil, domain.ErrIdentity
	}
	out, err := r.owner.store.FindTask(ctx, id)
	if err != nil {
		r.Fence()
		return nil, err
	}
	return out, nil // Never refresh/activate a positive projection from a read.
}
