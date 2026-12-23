package repo

import (
	"context"

	"github.com/legrch/farol/modules/chat/domain/session"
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
	Source(ctx context.Context, binding session.Binding, operationID string) (session.Original, bool, error)
	// PutSource keeps the original history before a summary of it is asked
	// for.
	PutSource(ctx context.Context, original session.Original) error
	// DeleteSource is refused while the operation is not proven over.
	DeleteSource(ctx context.Context, binding session.Binding, operationID string) error
}
