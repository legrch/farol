// Package folder delivers and acknowledges saved workspace edit outcomes.
package folder

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Deps are the owners around the folder commands.
type Deps struct {
	Records capability.FolderRecords
	Edits   capability.FolderEdits
	Journal capability.FolderJournal
	// Facts includes the desktop admission state.
	Facts       func() folder.Facts
	WithTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)
}

// kept is the context of a record write, which is finished whatever becomes of
// the caller: ended between the save of the document and its serving, it would
// leave the two apart. The write has its own time limit instead.
func (s *Service) kept(ctx context.Context) (context.Context, context.CancelFunc) {
	return s.deps.WithTimeout(context.WithoutCancel(ctx), folder.RecordLimit)
}

// Service keeps the receipts offered for acknowledgement.
type Service struct {
	deps     Deps
	mu       gate.Lock
	receipts map[string]capability.FolderReceipt
}

// New composes the owner. Nothing is read or written.
func New(deps Deps) *Service {
	return &Service{deps: deps, mu: gate.New(), receipts: map[string]capability.FolderReceipt{}}
}

// state is what the saved document says, false where it cannot be shown.
func (s *Service) state(ctx context.Context) (settings.State, bool) {
	return settings.Shown(s.deps.Records.Current(ctx))
}

// pending is the undelivered edit of the document, false without one.
func (s *Service) pending(ctx context.Context) (delivery.Pending, bool) {
	return delivery.PendingOf(s.deps.Records.Current(ctx))
}

// undelivered is the pending edit an operation names, with the refusal where it
// may not be asked about.
func (s *Service) undelivered(ctx context.Context, facts folder.Facts, operationID string) (delivery.Pending, string) {
	if facts.Editing {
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
func (s *Service) delivered(offer capability.FolderOffer) (connector.Outcome, *folder.Mutation, string) {
	if offer.Phase == "" {
		return connector.Uncertain(folder.CodeInProgress), nil, ""
	}
	var offered string
	if offer.Receipt.ID != "" {
		offered = offer.OperationID
		s.mu.Lock()
		s.receipts[offered] = offer.Receipt
		s.mu.Unlock()
	}
	switch {
	case offer.Phase == "completed" && offer.Written != nil:
		return connector.Succeeded(), &folder.Mutation{OperationID: offer.OperationID, WorkspaceID: offer.WorkspaceID, Receipt: *offer.Written,
			ResultRetention: offer.Retention, Redelivered: true}, offered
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
