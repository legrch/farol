package folder

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// ApplyCommand is the owner's approval of the waiting preview.
type ApplyCommand struct {
	OperationID      string
	OldText, NewText string
}

// ApplyResult is its answer.
type ApplyResult struct {
	connector.Outcome
	Mutation *folder.Mutation
	// Offered is the operation whose outcome Acknowledge would take, empty where
	// there is none.
	Offered string
}

// Apply makes the previewed edit, entered beside the desktop's tasks. Where it
// is not entered nothing is asked of what holds the edit. A second edit is
// refused before it is entered, as an edit under way refuses it: one operation is
// one entry, so a repeated request would end the entry of the edit under way.
//
// Apply consumes the preview before the edit is sent. The edit is sent once: an
// answer that was lost is unknown and nothing is sent again.
func (s *Service) Apply(ctx context.Context, cmd ApplyCommand) (*ApplyResult, error) {
	if !s.claim() {
		return &ApplyResult{Outcome: connector.Declined(folder.CodeInProgress)}, nil
	}
	defer func() {
		s.mu.lock()
		defer s.mu.unlock()
		s.entered = false
	}()
	leave, entered := s.deps.Enter(cmd.OperationID)
	if !entered {
		return &ApplyResult{Outcome: connector.Declined(folder.CodeInProgress)}, nil
	}
	defer leave()
	waiting, code := s.consume(ctx, s.deps.Facts(), cmd.OperationID)
	if code != "" {
		return &ApplyResult{Outcome: connector.Declined(code)}, nil
	}
	defer func() {
		s.mu.lock()
		defer s.mu.unlock()
		s.editing = false
	}()
	// The writer's hold covers the attempt and its record, not the later
	// delivery to the owner.
	defer func() {
		kept, cancel := s.kept(ctx)
		defer cancel()
		s.deps.Records.Release(kept, waiting.OperationID)
	}()
	// The edit goes under the caller's request: one that has ended sends nothing.
	offer, err := s.deps.Edits.Apply(ctx, capability.FolderEdit{OperationID: waiting.OperationID, Generation: waiting.generation,
		WorkspaceID: waiting.WorkspaceID, RelativePath: waiting.RelativePath, BeforeSHA256: waiting.BeforeSHA256,
		OldText: cmd.OldText, NewText: cmd.NewText})
	switch {
	case errors.Is(err, capability.EditUnsent):
		return &ApplyResult{Outcome: connector.Declined(folder.CodeMutationFailed)}, nil
	case err != nil || offer == nil:
		return &ApplyResult{Outcome: connector.Uncertain(folder.CodeMutationUnknown)}, nil
	}
	outcome, mutation, offered := s.delivered(*offer, false)
	return &ApplyResult{Outcome: outcome, Mutation: mutation, Offered: offered}, nil
}

// claim takes the place of the one edit that may be entered, false where it is
// taken.
func (s *Service) claim() bool {
	s.mu.lock()
	defer s.mu.unlock()
	if s.entered {
		return false
	}
	s.entered = true
	return true
}

// consume takes the preview of an operation and opens the one edit. A preview
// that no longer holds is dropped, and none is used twice.
func (s *Service) consume(ctx context.Context, facts folder.Facts, operationID string) (preview, string) {
	s.mu.lock()
	defer s.mu.unlock()
	if s.busy(facts) {
		return preview{}, folder.CodeInProgress
	}
	waiting := s.preview
	if waiting == nil || waiting.OperationID != operationID {
		return preview{}, folder.CodePreviewNotFound
	}
	code := s.unfit(ctx, *waiting)
	s.preview = nil
	if code != "" {
		return preview{}, code
	}
	s.editing = true
	return *waiting, ""
}

// unfit is why a waiting preview may not be sent, empty where it may.
func (s *Service) unfit(ctx context.Context, waiting preview) string {
	if folder.Expired(waiting.until, s.deps.Now()) {
		return folder.CodePreviewExpired
	}
	state, shown := s.state(ctx)
	if !shown {
		return folder.CodeUnavailable
	}
	if code := state.Unready(waiting.WorkspaceID, waiting.generation); code != "" {
		return code
	}
	switch {
	// Nothing is saved or sent into a root that is known to hang.
	case s.deps.Folders.Hangs(state.Folder(waiting.WorkspaceID).Root) || s.deps.Edits.Ready(ctx) != nil:
		return folder.CodeMutationFailed
	}
	if _, held := s.pending(ctx); held {
		return folder.CodeResultPending
	}
	return ""
}
