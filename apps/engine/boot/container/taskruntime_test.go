package container

// Shipping facade/service/admission owner are composed here. Only the storage,
// authority and provider ports are scripted; no native or live qualification.
import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/delegation"
	claudeclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/claude"
)

// The names the composition tests read the Task-owned inputs and results by.
type (
	TaskRuntimeInputs  = delegation.Inputs
	ClaudeTaskInputs   = claudeclient.Deferred
	TaskRuntime        = delegation.Runtime
	TaskRuntimeFailure = profilesvc.Failure
)

// Private one-task in-memory backing port, not a shipping persistence engine.
type taskRuntimeTestMemory struct {
	repo.AdmissionJournal   // what no test here reaches
	mu                      sync.Mutex
	snapshot                *repo.Snapshot
	ops                     map[string]repo.Operation
	failFinish              bool
	eventPublicationUnknown bool
	unreadable              atomic.Bool
}

func (j *taskRuntimeTestMemory) Lookup(_ context.Context, id string) (*repo.Operation, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.unreadable.Load() {
		return nil, task.ErrUnknown
	}
	out, ok := j.ops[id]
	if !ok {
		return nil, nil
	}
	return &out, nil
}

func (j *taskRuntimeTestMemory) Read(_ context.Context, id string) (*repo.Snapshot, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.unreadable.Load() {
		return nil, task.ErrUnknown
	}
	if j.snapshot == nil {
		return nil, nil
	}
	if j.snapshot.Task.ID != id {
		return nil, task.ErrNotFound
	}
	out := *j.snapshot
	return &out, nil
}

func (j *taskRuntimeTestMemory) Admit(_ context.Context, i task.Intent, revision uint64, prepared task.Task) (*repo.Admission, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if op, ok := j.ops[i.OperationID]; ok {
		return &repo.Admission{Operation: op, Snapshot: *j.snapshot}, nil
	}
	if j.snapshot == nil {
		if i.Action != task.Create || revision != 0 {
			return nil, task.ErrState
		}
		j.snapshot = &repo.Snapshot{Task: prepared}
	} else if i.Action == task.Create || j.snapshot.Revision != revision || j.snapshot.Pending != "" {
		return nil, task.ErrConflict
	}
	j.snapshot.Task = prepared
	j.snapshot.Pending = i.OperationID
	j.snapshot.Revision++
	op := repo.Operation{Intent: i, Receipt: task.Receipt{State: task.Uncertain}}
	j.ops[i.OperationID] = op
	return &repo.Admission{Operation: op, Snapshot: *j.snapshot, Claimed: true}, nil
}

func (j *taskRuntimeTestMemory) Progress(_ context.Context, id string, taskRuntimeTestRef task.Reference) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	op, ok := j.ops[id]
	if !ok || j.snapshot.Pending != id || !op.Lineage.Extend(taskRuntimeTestRef, op.Intent.Binding.Provider) {
		return task.ErrIdentity
	}
	op.Lineage = taskRuntimeTestRef
	j.ops[id] = op
	return nil
}

func (j *taskRuntimeTestMemory) Finish(_ context.Context, id string, r task.Receipt, next task.Task) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	op, ok := j.ops[id]
	if !ok || op.Settled || j.snapshot.Pending != id {
		return task.ErrState
	}
	if j.failFinish {
		return errors.New("private journal finish unknown")
	}
	op.Receipt = r
	op.Settled = true
	j.ops[id] = op
	j.snapshot.Task = next
	j.snapshot.Pending = ""
	j.snapshot.Revision++
	return nil
}

func (j *taskRuntimeTestMemory) Observe(_ context.Context, before repo.Snapshot, next task.Task) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if *j.snapshot != before || before.Pending != "" || before.Task.Reference != next.Reference {
		return task.ErrConflict
	}
	j.snapshot.Task = next
	j.snapshot.Revision++
	if next.Lifecycle.Terminal() {
		op := j.ops[next.DispatchID]
		op.Receipt.Lifecycle = next.Lifecycle
		op.Receipt.Result = next.Result
		j.ops[next.DispatchID] = op
	}
	return nil
}

func (j *taskRuntimeTestMemory) Fenced() bool { return j.unreadable.Load() }

func (j *taskRuntimeTestMemory) Unreadable() bool { return j.unreadable.Load() }

func (j *taskRuntimeTestMemory) Invalidate(_ context.Context, before repo.Snapshot) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if *j.snapshot != before {
		return task.ErrConflict
	}
	j.snapshot.Task.Admission.State = task.AdmissionRevoked
	j.snapshot.Revision++
	return nil
}

type taskRuntimeTestAuthority struct {
	binding               task.Binding
	resolves              int
	resolveErr, errorRead error
}

func (a *taskRuntimeTestAuthority) Resolve(_ context.Context, q task.Selection) (task.Binding, error) {
	a.resolves++
	if a.resolveErr != nil {
		return task.Binding{}, a.resolveErr
	}
	b := a.binding
	if q.Provider != b.Provider || q.ProjectID != b.ProjectID || q.WorkspaceID != b.WorkspaceID || q.ModelAlias != b.ModelAlias || q.Effort != b.Effort {
		return task.Binding{}, task.ErrUnavailable
	}
	return b, nil
}

func (a *taskRuntimeTestAuthority) Recheck(_ context.Context, b task.Binding) error {
	if a.errorRead != nil {
		return a.errorRead
	}
	if b != a.binding {
		return task.ErrIdentity
	}
	return nil
}

func (*taskRuntimeTestAuthority) RecheckParent(_ context.Context, p task.Parent) error {
	if p != (task.Parent{ThreadID: "parent", TurnID: "parent-turn"}) {
		return task.ErrIdentity
	}
	return nil
}
