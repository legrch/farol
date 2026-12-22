package port

import (
	"context"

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
