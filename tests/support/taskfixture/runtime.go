// Package taskfixture supplies the scripted Task storage, authority, Codex pipe
// and framed peer that the container tests and the integration tests share.
// Nothing here is native or live evidence.
package taskfixture

// Only the storage and authority ports are scripted; no native or live
// qualification.
import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Private one-task in-memory backing port, not a shipping persistence engine.
type TaskRuntimeTestMemory struct {
	repo.AdmissionJournal   // what no test here reaches
	Mu                      sync.Mutex
	Snapshot                *repo.Snapshot
	Ops                     map[string]repo.OperationRecord
	failFinish              bool
	EventPublicationUnknown bool
	Broken                  atomic.Bool
}

func (j *TaskRuntimeTestMemory) Lookup(_ context.Context, id string) (*repo.OperationRecord, error) {
	j.Mu.Lock()
	defer j.Mu.Unlock()
	if j.Broken.Load() {
		return nil, domain.ErrUnknown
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
		return nil, domain.ErrUnknown
	}
	if j.Snapshot == nil {
		return nil, nil
	}
	if j.Snapshot.Task.ID() != id {
		return nil, domain.ErrNotFound
	}
	out := *j.Snapshot
	return &out, nil
}

func (j *TaskRuntimeTestMemory) Admit(_ context.Context, p repo.AdmitParams) (*repo.Admission, error) {
	j.Mu.Lock()
	defer j.Mu.Unlock()
	if op, ok := j.Ops[p.Intent.OperationID]; ok {
		return &repo.Admission{Operation: op, Snapshot: *j.Snapshot}, nil
	}
	if j.Snapshot == nil {
		if p.Intent.Action != task.Create || p.Revision != 0 {
			return nil, domain.ErrState
		}
		j.Snapshot = &repo.Snapshot{Task: p.Prepared}
	} else if p.Intent.Action == task.Create || j.Snapshot.Revision != p.Revision || j.Snapshot.Pending != "" {
		return nil, domain.ErrConflict
	}
	j.Snapshot.Task = p.Prepared
	j.Snapshot.Pending = p.Intent.OperationID
	j.Snapshot.Revision++
	op := repo.OperationRecord{Intent: p.Intent, Receipt: task.Receipt{State: task.Uncertain}}
	j.Ops[p.Intent.OperationID] = op
	return &repo.Admission{Operation: op, Snapshot: *j.Snapshot, Claimed: true}, nil
}

func (j *TaskRuntimeTestMemory) Progress(_ context.Context, p repo.ProgressParams) error {
	j.Mu.Lock()
	defer j.Mu.Unlock()
	op, ok := j.Ops[p.OperationID]
	if !ok || j.Snapshot.Pending != p.OperationID || !op.Lineage.Extend(p.Lineage, op.Intent.Binding.Provider) {
		return domain.ErrIdentity
	}
	op.Lineage = p.Lineage
	j.Ops[p.OperationID] = op
	return nil
}

func (j *TaskRuntimeTestMemory) Finish(_ context.Context, p repo.FinishParams) error {
	j.Mu.Lock()
	defer j.Mu.Unlock()
	op, ok := j.Ops[p.OperationID]
	if !ok || op.Settled || j.Snapshot.Pending != p.OperationID {
		return domain.ErrState
	}
	if j.failFinish {
		return errors.New("private journal finish unknown")
	}
	op.Receipt = p.Receipt
	op.Settled = true
	j.Ops[p.OperationID] = op
	j.Snapshot.Task = p.Task
	j.Snapshot.Pending = ""
	j.Snapshot.Revision++
	return nil
}

func (j *TaskRuntimeTestMemory) Observe(_ context.Context, p repo.ObserveParams) error {
	j.Mu.Lock()
	defer j.Mu.Unlock()
	if *j.Snapshot != p.Snapshot || p.Snapshot.Pending != "" || p.Snapshot.Task.Reference() != p.Task.Reference() {
		return domain.ErrConflict
	}
	j.Snapshot.Task = p.Task
	j.Snapshot.Revision++
	if p.Task.Lifecycle().Terminal() {
		op := j.Ops[p.Task.DispatchID()]
		op.Receipt.Lifecycle = p.Task.Lifecycle()
		op.Receipt.Result = p.Task.Result()
		j.Ops[p.Task.DispatchID()] = op
	}
	return nil
}

func (j *TaskRuntimeTestMemory) Fenced() bool { return j.Broken.Load() }

func (j *TaskRuntimeTestMemory) Unreadable() bool { return j.Broken.Load() }

func (j *TaskRuntimeTestMemory) Invalidate(_ context.Context, before repo.Snapshot) error {
	j.Mu.Lock()
	defer j.Mu.Unlock()
	if *j.Snapshot != before {
		return domain.ErrConflict
	}
	j.Snapshot.Task = j.Snapshot.Task.Revoked()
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
		return task.Binding{}, domain.ErrUnavailable
	}
	return b, nil
}

func (a *TaskRuntimeTestAuthority) Recheck(_ context.Context, b task.Binding) error {
	if a.ErrorRead != nil {
		return a.ErrorRead
	}
	if b != a.Binding {
		return domain.ErrIdentity
	}
	return nil
}
