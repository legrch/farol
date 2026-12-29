package folder

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// ApplyCommand is the owner's approval of the waiting preview.
type ApplyCommand struct {
	Facts            Facts
	OperationID      string
	OldText, NewText string
}

// ApplyResult is its answer.
type ApplyResult struct {
	Outcome
	Mutation *Mutation
}

// Apply consumes the preview before the edit is sent. The edit is sent once: an
// answer that was lost is unknown and nothing is sent again.
func (s *Service) Apply(ctx context.Context, command ApplyCommand) (*ApplyResult, error) {
	waiting, code := s.consume(ctx, command)
	if code != "" {
		return &ApplyResult{Outcome: refused(code)}, nil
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
		s.deps.Records.ReleaseEdit(kept, waiting.OperationID)
	}()
	// The edit goes under the caller's request: one that has ended sends nothing.
	offer, err := s.deps.Edits.Apply(ctx, capability.FolderEdit{OperationID: waiting.OperationID, Generation: waiting.generation,
		WorkspaceID: waiting.WorkspaceID, RelativePath: waiting.RelativePath, BeforeSHA256: waiting.BeforeSHA256,
		OldText: command.OldText, NewText: command.NewText})
	switch {
	case errors.Is(err, capability.EditUnsent):
		return &ApplyResult{Outcome: refused(rules.CodeMutationFailed)}, nil
	case err != nil || offer == nil:
		return &ApplyResult{Outcome: unknown(rules.CodeMutationUnknown)}, nil
	}
	outcome, mutation := s.delivered(*offer, false)
	return &ApplyResult{Outcome: outcome, Mutation: mutation}, nil
}

// Mutation is the outcome of an edit as the owner is shown it.
type Mutation struct {
	OperationID, WorkspaceID string
	rules.Written
	ResultRetention string
	Redelivered     bool
}

// consume takes the preview of an operation and opens the one edit. A preview
// that no longer holds is dropped, and none is used twice.
func (s *Service) consume(ctx context.Context, command ApplyCommand) (preview, string) {
	s.mu.lock()
	defer s.mu.unlock()
	if s.busy(command.Facts) {
		return preview{}, rules.CodeInProgress
	}
	waiting := s.preview
	if waiting == nil || waiting.OperationID != command.OperationID {
		return preview{}, rules.CodePreviewNotFound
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
	if rules.Expired(waiting.until, s.deps.Now()) {
		return rules.CodePreviewExpired
	}
	state, shown := s.state(ctx)
	if !shown {
		return rules.CodeUnavailable
	}
	w, step := find(state, waiting.WorkspaceID), state.Step.Verified
	switch {
	case w == nil || w.Access != authority.WriteAccess || state.Computer.Generation != waiting.generation ||
		step == nil || step.WorkspaceID == nil || *step.WorkspaceID != waiting.WorkspaceID || step.ConfigRevision != waiting.generation:
		return rules.CodeUnverified
	// Nothing is saved or sent into a root that is known to hang.
	case s.hangs(w.Root) || s.deps.Edits.Ready(ctx) != nil:
		return rules.CodeMutationFailed
	}
	if _, held := s.pending(ctx); held {
		return rules.CodeResultPending
	}
	return ""
}

// delivered is one offered outcome as the owner is shown it, with its receipt
// kept for the acknowledgement.
func (s *Service) delivered(offer capability.FolderOffer, redelivered bool) (Outcome, *Mutation) {
	if offer.Phase == "" {
		return unknown(rules.CodeInProgress), nil
	}
	if offer.Receipt.ID != "" {
		s.mu.lock()
		s.receipts[offer.OperationID] = offer.Receipt
		s.mu.unlock()
	}
	switch {
	case offer.Phase == "completed" && offer.Written != nil:
		return done(), &Mutation{OperationID: offer.OperationID, WorkspaceID: offer.WorkspaceID, Written: *offer.Written,
			ResultRetention: offer.Retention, Redelivered: redelivered}
	case offer.Phase == "completed":
		return unknown(rules.CodeMutationUnknown), nil
	}
	// Only a proven failure is settled: any other phase stays unknown under the
	// code the desktop showed for it.
	code := rules.Mutations.Code(offer.Failure)
	if offer.Phase != "failed" || code == rules.CodeMutationUnknown {
		return unknown(code), nil
	}
	return Outcome{Status: Done, Code: code}, nil
}
