package repo

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// ContextStore is what compaction keeps of one task's context. A failed call
// carries its kind: failure.Unknown when the change may or may not have
// happened, any other kind when nothing changed. An absent record is not an
// error.
type ContextStore interface {
	Load(ctx context.Context, binding session.Binding) (session.Session, bool, error)
	// Save replaces the durable session. It needs the grant while a lease of
	// the session stands.
	Save(ctx context.Context, next session.Session, grant *session.Grant) error
	// Admit takes the task's lease and records the request of one epoch and
	// source boundary. An answer with neither a grant nor a conflict means
	// that the lease is busy: this process holds it already, or another stayed
	// at work on a lease too long.
	Admit(ctx context.Context, binding session.Binding, sourceEpoch int64, request session.Request) (session.Admitted, error)
	Release(ctx context.Context, grant session.Grant) error
	Checkpoint(ctx context.Context, binding session.Binding, id string) (session.Envelope, bool, error)
	// PutCheckpoint succeeds only once the checkpoint is durable. A repeat of
	// one already there proves that again.
	PutCheckpoint(ctx context.Context, checkpoint session.Envelope) error
	// DeleteCheckpoint removes the checkpoint of a compaction that is given up.
	// There being none is done.
	DeleteCheckpoint(ctx context.Context, binding session.Binding, id string) error
	Source(ctx context.Context, binding session.Binding, operationID string) (session.Original, bool, error)
	// PutSource keeps the original history before a summary of it is asked
	// for.
	PutSource(ctx context.Context, original session.Original) error
	// DeleteSource is refused while the operation is not proven over.
	DeleteSource(ctx context.Context, binding session.Binding, operationID string) error
}

// Recovery is what one start's reconciliation concluded about the execution
// fence. Unresolved and Held are absent where a start has nothing to say of
// them.
type Recovery struct {
	At         time.Time
	Status     string
	Code       string
	Unresolved *int
	Held       *bool
}

// ContextRecoveries keeps what the last start concluded, for diagnostics.
type ContextRecoveries interface {
	PutRecovery(ctx context.Context, recovery Recovery) error
}

// ContextCheckpoints reads the checkpoints a context keeps.
type ContextCheckpoints interface {
	Checkpoint(ctx context.Context, binding session.Binding, id string) (session.Envelope, bool, error)
}

// ContextTraces is what the summary requests of one task leave beside its
// session. Errors carry their kind as those of ContextStore do.
type ContextTraces interface {
	Attempt(ctx context.Context, binding session.Binding, operationID string) (session.Attempt, bool, error)
	// PutAttempt only moves an attempt forward.
	PutAttempt(ctx context.Context, attempt session.Attempt) error
	DeleteAttempt(ctx context.Context, binding session.Binding, operationID string) error
	Summary(ctx context.Context, binding session.Binding, operationID string) (session.Summary, bool, error)
	PutSummary(ctx context.Context, summary session.Summary) error
	DeleteSummary(ctx context.Context, binding session.Binding, operationID string) error
	Retirement(ctx context.Context, binding session.Binding) (session.Retirement, bool, error)
	PutRetirement(ctx context.Context, retirement session.Retirement) error
}

// ContextTasks is what a start and a close of tasks do with every stored
// context. One that cannot be read is an error or an unreadable entry, never a
// missing one.
type ContextTasks interface {
	Tasks(ctx context.Context) ([]session.TaskBinding, error)
	Attempts(ctx context.Context, binding session.Binding) ([]session.Attempt, error)
	// DeleteTask is refused while a publication of the task is open.
	DeleteTask(ctx context.Context, binding session.Binding) error
	// Sweep deletes what closed tasks left, only of a loaded inventory.
	Sweep(ctx context.Context, live session.Inventory, bindingFor func(taskID string) session.Binding) (session.Swept, error)
}
