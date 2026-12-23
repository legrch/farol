package peer

import (
	"context"

	"github.com/legrch/farol/modules/computer/domain/document"
)

// What a change of the settings document asks of the owners around it.

// DocumentAuthority serves the Computer approval of the saved settings.
type DocumentAuthority interface {
	// Withdraw stops serving the current approval before it is replaced.
	Withdraw(context.Context) (DocumentPublisher, error)
}

// DocumentPublisher serves the approval of the exact document read back after
// the write.
type DocumentPublisher interface {
	Publish(context.Context, *document.Object) error
}

// DocumentTasks says whether a change moves what running Tasks were given.
type DocumentTasks interface {
	Changed(ctx context.Context, before, after *document.Object) (bool, error)
}

// DocumentModels says whether the saved Task model policy resolves a model for
// a Codex Task.
type DocumentModels interface {
	Ready(ctx context.Context, revision uint64, tasks any) bool
}

// DocumentLeases excludes an application update from a guarded edit's durable
// phase. A nil lease with no error says the other side holds it.
type DocumentLeases interface {
	Acquire(context.Context) (DocumentLease, error)
}

// DocumentLease is one hold.
type DocumentLease interface {
	// Verify reports that the hold is still the one on disk.
	Verify(context.Context) bool
	Release(context.Context)
}
