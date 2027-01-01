// Package folder owns the guarded edit of an approved folder, from the choice of
// its file to the acknowledged outcome, with the list and the search of a
// verified folder. The desktop keeps the native pickers and dialogs and the
// display, and what only it knows is read as Facts. What is picked, added and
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
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// Deps are the owners around the folder commands.
type Deps struct {
	Records capability.FolderRecords
	Browser capability.FolderBrowser
	Edits   capability.FolderEdits
	Journal capability.FolderJournal
	// Folders reads the saved roots and knows which of them hang.
	Folders capability.FolderReads
	// Facts is what the desktop pushed of itself and what holds the connector's
	// slot. No request says any of it. An edit under way is not in it, for every
	// edit is made by the owner of the folders, who sees it.
	Facts func() folder.Facts
	// Enter enters one edit beside the desktop's tasks; false where nothing is
	// admitted or a drain holds edits off.
	Enter func(operation string) (leave func(), entered bool)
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
	return s.deps.WithTimeout(context.WithoutCancel(ctx), folder.RecordLimit)
}

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock() {
	g <- struct{}{}
}

func (g gate) unlock() {
	<-g
}

// Service is the one owner of the guarded edit and of what is read for it.
type Service struct {
	deps     Deps
	mu       gate
	choosing *folder.Choice
	preview  *preview
	receipts map[string]capability.FolderReceipt
	editing  bool
	// entered is held by the one edit that may be entered.
	entered bool
}

// New composes the owner. Nothing is read or written.
func New(deps Deps) *Service {
	return &Service{deps: deps, mu: make(gate, 1), receipts: map[string]capability.FolderReceipt{}}
}

// readBound is the bound of the folder reads of one command of the owner. It is not the
// caller's: a caller that has gone changes nothing of what is found.
func (s *Service) readBound(ctx context.Context) (context.Context, context.CancelFunc) {
	return s.deps.WithTimeout(context.WithoutCancel(ctx), folder.ReadLimit)
}

// preview is the one edit the owner may still approve.
type preview struct {
	folder.Preview
	generation uint64
	until      time.Time
}

// state is what the saved document says, false where it cannot be shown.
func (s *Service) state(ctx context.Context) (settings.State, bool) {
	return settings.Shown(s.deps.Records.Current(ctx))
}

// verified is a folder usable now: the Computer step verified it at this
// generation and it carries the identity that verification bound. The code is
// empty where it is.
func (s *Service) verified(ctx context.Context, workspaceID string) (snapshot.Workspace, settings.State, string) {
	state, shown := s.state(ctx)
	if !shown {
		return snapshot.Workspace{}, state, folder.CodeNotFound
	}
	w, code := state.Usable(workspaceID)
	return w, state, code
}

// busy reports an edit under way. It is called with mu held.
func (s *Service) busy(facts folder.Facts) bool {
	return s.editing || facts.Editing
}

// pending is the undelivered edit of the document, false without one.
func (s *Service) pending(ctx context.Context) (delivery.Pending, bool) {
	return delivery.PendingOf(s.deps.Records.Current(ctx))
}

// undelivered is the pending edit an operation names, with the refusal where it
// may not be asked about.
func (s *Service) undelivered(ctx context.Context, facts folder.Facts, operationID string) (delivery.Pending, string) {
	s.mu.lock()
	busy := s.busy(facts)
	s.mu.unlock()
	if busy {
		return delivery.Pending{}, folder.CodeInProgress
	}
	if _, shown := s.state(ctx); !shown {
		return delivery.Pending{}, folder.CodeUnavailable
	}
	held, found := s.pending(ctx)
	if !found || held.OperationID != operationID {
		return delivery.Pending{}, folder.CodeNotPending
	}
	return held, ""
}

// marked reports that nothing is left to mark for an edit in this folder: the
// Computer carries the mark, or the folder is no longer approved, and removing
// it ended what the mark ends. The rule of the mark refuses such a folder, so
// waiting for it would keep the record for good. shown is false where no
// document can be read, and marked with it.
func (s *Service) marked(ctx context.Context, workspaceID string) (marked, shown bool) {
	state, shown := s.state(ctx)
	return shown && (state.Step.OutcomeUnknown || state.Folder(workspaceID) == nil), shown
}

// delivered is one offered outcome as the owner is shown it, with its receipt
// kept for the acknowledgement.
func (s *Service) delivered(offer capability.FolderOffer, redelivered bool) (connector.Outcome, *folder.Mutation, string) {
	if offer.Phase == "" {
		return connector.Uncertain(folder.CodeInProgress), nil, ""
	}
	var offered string
	if offer.Receipt.ID != "" {
		offered = offer.OperationID
		s.mu.lock()
		s.receipts[offered] = offer.Receipt
		s.mu.unlock()
	}
	switch {
	case offer.Phase == "completed" && offer.Written != nil:
		return connector.Succeeded(), &folder.Mutation{OperationID: offer.OperationID, WorkspaceID: offer.WorkspaceID, Receipt: *offer.Written,
			ResultRetention: offer.Retention, Redelivered: redelivered}, offered
	case offer.Phase == "completed":
		return connector.Uncertain(folder.CodeMutationUnknown), nil, offered
	}
	// Only a proven failure is settled: any other phase stays unknown under the
	// code the desktop showed for it.
	code := folder.Mutations.Code(offer.Failure)
	if offer.Phase != "failed" || code == folder.CodeMutationUnknown {
		return connector.Uncertain(code), nil, offered
	}
	return connector.Outcome{Status: connector.RecordDone, Code: code}, nil, offered
}
