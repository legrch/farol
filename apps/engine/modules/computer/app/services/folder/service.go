// Package folder owns the guarded edit of an approved folder, from the choice of
// its file to the acknowledged outcome, with the list and the search of a
// verified folder. The desktop keeps the native pickers and dialogs and the
// display, and passes what only it knows as Facts. What is picked, added and
// measured of a folder belongs to capabilities/folder.
//
// Every answer is done, refused (nothing was recorded or sent) or unknown, which
// is never retried by itself.
//
// A command reads folders within one bound and then answers without what it did
// not get: a read of a volume that hangs cannot be cancelled. The bound covers no
// write and no edit.
//
// mu guards the choice, the preview, the receipts and the one edit under way. It
// is held over no write and no read; under it only the settings owner's snapshot,
// the edit owner's readiness and whether a root hangs are asked.
package folder

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// Dependencies are the owners around the folder commands.
type Dependencies struct {
	Records capability.FolderRecords
	Browser capability.FolderBrowser
	Edits   capability.FolderEdits
	Journal capability.FolderJournal
	// Folders reads the saved roots and knows which of them hang.
	Folders capability.FolderReads
	// Now keeps its monotonic reading: a preview ends by either clock.
	Now func() time.Time
	// NewID names a preview, in the form the window requires of one: a version 4
	// UUID.
	NewID func() string
	// WithTimeout is the context function of that name, injected because this
	// layer may not reach it. It bounds a record write and the reads of folders.
	WithTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)
}

// kept is the context of a record write, which is finished whatever becomes of
// the caller: ended between the save of the document and its serving, it would
// leave the two apart. The write has its own time limit instead.
func (s *Service) kept(ctx context.Context) (context.Context, context.CancelFunc) {
	return s.deps.WithTimeout(context.WithoutCancel(ctx), rules.RecordLimit)
}

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock() { g <- struct{}{} }

func (g gate) unlock() { <-g }

// Service is the one owner of the guarded edit and of what is read for it.
type Service struct {
	deps     Dependencies
	mu       gate
	choosing *rules.Choice
	preview  *preview
	receipts map[string]capability.FolderReceipt
	editing  bool
}

// New composes the owner. Nothing is read or written.
func New(deps Dependencies) *Service {
	return &Service{deps: deps, mu: make(gate, 1), receipts: map[string]capability.FolderReceipt{}}
}

// readBound is the bound of the folder reads of one command of the owner. It is not the
// caller's: a caller that has gone changes nothing of what is found.
func (s *Service) readBound(ctx context.Context) (context.Context, context.CancelFunc) {
	return s.deps.WithTimeout(context.WithoutCancel(ctx), rules.ReadLimit)
}
