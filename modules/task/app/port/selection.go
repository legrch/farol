package port

import (
	"context"
	"time"

	"github.com/legrch/farol/modules/task/domain/task"
)

// SelectedScratch is the qualified private directory one selected read is given.
// Device and Inode let the client boundary refuse a directory swapped in later.
type SelectedScratch struct {
	Path          string
	Device, Inode uint64
}

// SelectedJoins are the two original facts a scratch release requires. Neither
// is inferred from cancellation or from a close request.
type SelectedJoins struct{ OriginalClientExit, ReadHandlersDrained bool }

// SelectedDirectory holds the scratch of one selected read. Open allocates at
// most once; Close releases the original pins once.
type SelectedDirectory interface {
	Open(context.Context) (SelectedScratch, error)
	Close(context.Context, SelectedJoins) error
}

// SelectedThread is one provider observation of the sealed selection.
type SelectedThread struct {
	Binding                                task.Binding
	Reference                              task.Reference
	Lifecycle                              task.Lifecycle
	Text, Source, Snapshot, ResultEvidence string
	Retained                               bool
}

type SelectedReader interface {
	ReadSelected(ctx context.Context, includeResult bool) (*SelectedThread, error)
}

// SelectedSelection is what selecting from an opened source produced.
// Unattempted states that a refusal preceded any provider client attempt.
type SelectedSelection struct {
	Reader      SelectedReader
	Unattempted bool
}

type SelectedSource interface {
	Select(context.Context, SelectedScratch) (SelectedSelection, error)
	Close(context.Context) error
}

// SelectedProfiles opens the source of a selected read. A source returned beside
// an error is still retained and closed by the caller.
type SelectedProfiles interface {
	OpenSelected(context.Context) (SelectedSource, error)
}

// SelectedPublication is what the current publication names for one selected
// read. Authority is the grant compared whole, so its dynamic type must be
// comparable.
type SelectedPublication struct {
	Authority any
	Binding   task.Binding
	Reference task.Reference
}

// SelectedOwner reads the publication under its owner's current-publication
// gate. It only copies values.
type SelectedOwner func(context.Context) (SelectedPublication, error)

// SelectedLease narrows one read. Current fails once the lease no longer holds.
type SelectedLease struct {
	Deadline time.Time
	Current  func(context.Context) error
}

// SelectedAdmission admits one read under the lease of its socket.
type SelectedAdmission func(context.Context) (SelectedLease, error)
