package peer

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/proof"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// What a change of the settings document asks of the owners around it.

type AmendParams struct {
	Saved    *document.Object
	Measured *proof.Controls
}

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
	Served() settings.Served
	// Amend has the publication that serves this saved document say what was
	// measured since, in place: whoever is bound to it stays bound. Where none
	// serves it, nothing is done, which is false, and the next publication says it.
	Amend(context.Context, AmendParams) (amended bool, err error)
}

type PublishParams struct {
	Saved    *document.Object
	Measured *proof.Controls
}

// DocumentPublisher serves the approval of the exact document read back after
// the write, with what was measured of its Codex; nil measured travels as nothing.
// A document that nothing may be served of is published to nobody: that is neither
// acknowledged nor an error.
type DocumentPublisher interface {
	Publish(context.Context, PublishParams) (acknowledged bool, err error)
}

// DocumentFacts is what a publication of the saved settings says beside its
// approval: their facts at one moment and what was measured of their Codex.
type DocumentFacts struct {
	Snapshot  []byte
	NowMillis int64
	Controls  *proof.Controls
}

type CarryParams struct {
	Facts    *DocumentFacts
	Approval authority.Approval
}

// DocumentCarrier has the owner of the tasks derive what a publication carries
// for it from those facts and the approval they are published with. The value is
// that owner's: the publication keeps it and hands it back. Nil facts say
// nothing of a task.
type DocumentCarrier interface {
	Carry(context.Context, CarryParams) (carried any, err error)
}

type ChangedParams struct {
	Before *document.Object
	After  *document.Object
}

// DocumentTasks says whether a change moves what running Tasks were given.
type DocumentTasks interface {
	Changed(context.Context, ChangedParams) (bool, error)
}

// DocumentLeases excludes other processes from a guarded edit's durable phase. A nil lease with no error says the other side holds it.
type DocumentLeases interface {
	Acquire(context.Context) (DocumentLease, error)
}

// DocumentLease is one hold.
type DocumentLease interface {
	// Verify reports that the hold is still the one on disk.
	Verify(context.Context) bool
	Release(context.Context)
}

type PublicationListener interface {
	Wake()
}
