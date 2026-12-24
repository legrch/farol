package peer

import (
	"context"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// What a change of the settings document asks of the owners around it.

// DocumentAuthority serves the Computer approval of the saved settings. What a
// pending original Stop refuses, here and in a publication, wraps
// journal.ErrStopPending.
type DocumentAuthority interface {
	// Withdraw stops serving the current approval before it is replaced.
	Withdraw(context.Context) (DocumentPublisher, error)
	// Hold stops serving in this engine alone, with no protected state read or
	// written: from then on nothing is served until a later publication. An
	// error says that this cannot be proven.
	Hold(context.Context) error
	// Served is the last acknowledged publication. It waits for no one.
	Served() Served
	// Behind reports that the publication of the same document would now say
	// more, so the next write makes one. It waits for no one.
	Behind() bool
	// Amend has the publication that serves this saved document say that, in
	// place: whoever is bound to it stays bound. Where none serves it, nothing
	// is done and the next publication says it.
	Amend(context.Context, *document.Object) error
}

// The kinds of what a publication of the saved settings serves.
const (
	ServedNone    = "none"
	ServedEmpty   = "empty"
	ServedGranted = "granted"
)

// Served is what the publication of the saved settings serves: nothing, an
// explicit empty approval, or one that grants folders.
type Served struct {
	Kind        string
	Publication *connector.Publication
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
