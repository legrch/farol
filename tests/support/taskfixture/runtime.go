// Package taskfixture supplies the scripted Task storage, authority, Codex pipe
// and framed peer that the container tests and the integration tests share.
// Nothing here is native or live evidence.
package taskfixture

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
type TaskRuntimeTestMemory struct {
	repo.AdmissionJournal   // what no test here reaches
	Mu                      sync.Mutex
	Snapshot                *repo.Snapshot
	Ops                     map[string]repo.Operation
	failFinish              bool
	EventPublicationUnknown bool
	Broken                  atomic.Bool
}

func (j *TaskRuntimeTestMemory) Lookup(_ context.Context, id string) (*repo.Operation, error) {
	j.Mu.Lock()
	defer j.Mu.Unlock()
	if j.Broken.Load() {
		return nil, task.ErrUnknown
	}
	out, ok := j.Ops[id]
	if !ok {
		return nil, nil
	}
	return &out, nil
}

func (j *TaskRuntimeTestMemory) Read(_ context.Context, id string) (*repo.Snapshot, error) {
	j.Mu.Lock()
	defer j.Mu.Unlock()
	if j.Broken.Load() {
		return nil, task.ErrUnknown
	}
	if j.Snapshot == nil {
		return nil, nil
	}
	if j.Snapshot.Task.ID != id {
		return nil, task.ErrNotFound
	}
	out := *j.Snapshot
	return &out, nil
}

func (j *TaskRuntimeTestMemory) Admit(_ context.Context, i task.Intent, revision uint64, prepared task.Task) (*repo.Admission, error) {
	j.Mu.Lock()
	defer j.Mu.Unlock()
	if op, ok := j.Ops[i.OperationID]; ok {
		return &repo.Admission{Operation: op, Snapshot: *j.Snapshot}, nil
	}
	if j.Snapshot == nil {
		if i.Action != task.Create || revision != 0 {
			return nil, task.ErrState
		}
		j.Snapshot = &repo.Snapshot{Task: prepared}
	} else if i.Action == task.Create || j.Snapshot.Revision != revision || j.Snapshot.Pending != "" {
		return nil, task.ErrConflict
	}
	j.Snapshot.Task = prepared
	j.Snapshot.Pending = i.OperationID
	j.Snapshot.Revision++
	op := repo.Operation{Intent: i, Receipt: task.Receipt{State: task.Uncertain}}
	j.Ops[i.OperationID] = op
	return &repo.Admission{Operation: op, Snapshot: *j.Snapshot, Claimed: true}, nil
}

func (j *TaskRuntimeTestMemory) Progress(_ context.Context, id string, taskRuntimeTestRef task.Reference) error {
	j.Mu.Lock()
	defer j.Mu.Unlock()
	op, ok := j.Ops[id]
	if !ok || j.Snapshot.Pending != id || !op.Lineage.Extend(taskRuntimeTestRef, op.Intent.Binding.Provider) {
		return task.ErrIdentity
	}
	op.Lineage = taskRuntimeTestRef
	j.Ops[id] = op
	return nil
}

func (j *TaskRuntimeTestMemory) Finish(_ context.Context, id string, r task.Receipt, next task.Task) error {
	j.Mu.Lock()
	defer j.Mu.Unlock()
	op, ok := j.Ops[id]
	if !ok || op.Settled || j.Snapshot.Pending != id {
		return task.ErrState
	}
	if j.failFinish {
		return errors.New("private journal finish unknown")
	}
	op.Receipt = r
	op.Settled = true
	j.Ops[id] = op
	j.Snapshot.Task = next
	j.Snapshot.Pending = ""
	j.Snapshot.Revision++
	return nil
}

func (j *TaskRuntimeTestMemory) Observe(_ context.Context, before repo.Snapshot, next task.Task) error {
	j.Mu.Lock()
	defer j.Mu.Unlock()
	if *j.Snapshot != before || before.Pending != "" || before.Task.Reference != next.Reference {
		return task.ErrConflict
	}
	j.Snapshot.Task = next
	j.Snapshot.Revision++
	if next.Lifecycle.Terminal() {
		op := j.Ops[next.DispatchID]
		op.Receipt.Lifecycle = next.Lifecycle
		op.Receipt.Result = next.Result
		j.Ops[next.DispatchID] = op
	}
	return nil
}

func (j *TaskRuntimeTestMemory) Fenced() bool { return j.Broken.Load() }

func (j *TaskRuntimeTestMemory) Unreadable() bool { return j.Broken.Load() }

func (j *TaskRuntimeTestMemory) Invalidate(_ context.Context, before repo.Snapshot) error {
	j.Mu.Lock()
	defer j.Mu.Unlock()
	if *j.Snapshot != before {
		return task.ErrConflict
	}
	j.Snapshot.Task.Admission.State = task.AdmissionRevoked
	j.Snapshot.Revision++
	return nil
}

type TaskRuntimeTestAuthority struct {
	Binding               task.Binding
	Resolves              int
	resolveErr, ErrorRead error
}

func (a *TaskRuntimeTestAuthority) Resolve(_ context.Context, q task.Selection) (task.Binding, error) {
	a.Resolves++
	if a.resolveErr != nil {
		return task.Binding{}, a.resolveErr
	}
	b := a.Binding
	if q.Provider != b.Provider || q.ProjectID != b.ProjectID || q.WorkspaceID != b.WorkspaceID || q.ModelAlias != b.ModelAlias || q.Effort != b.Effort {
		return task.Binding{}, task.ErrUnavailable
	}
	return b, nil
}

func (a *TaskRuntimeTestAuthority) Recheck(_ context.Context, b task.Binding) error {
	if a.ErrorRead != nil {
		return a.ErrorRead
	}
	if b != a.Binding {
		return task.ErrIdentity
	}
	return nil
}

func (*TaskRuntimeTestAuthority) RecheckParent(_ context.Context, p task.Parent) error {
	if p != (task.Parent{ThreadID: "parent", TurnID: "parent-turn"}) {
		return task.ErrIdentity
	}
	return nil
}
