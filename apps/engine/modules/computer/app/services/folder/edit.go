package folder

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// choice is the folder a file is being chosen in, as it was when the choice was
// asked for.
type choice struct {
	workspaceID, root string
	generation        uint64
}

// preview is the one edit the owner may still approve.
type preview struct {
	Preview
	generation uint64
	until      time.Time
}

// Preview is what the owner reviews before an edit.
type Preview struct {
	OperationID, WorkspaceID, RelativePath string
	Bytes                                  uint64
	BeforeSHA256, ExpiresAt                string
}

// PrepareCommand asks to preview an edit in one folder.
type PrepareCommand struct {
	Facts       Facts
	WorkspaceID string
}

// PrepareResult is the preview that already waits, or the folder whose file the
// desktop has to choose.
type PrepareResult struct {
	Outcome
	Preview *Preview
	Root    string
}

// busy reports an edit under way. It is called with mu held.
func (s *Service) busy(facts Facts) bool { return s.editing || facts.Editing }

// pending is the undelivered edit of the document, false without one.
func (s *Service) pending(ctx context.Context) (capability.FolderPending, bool) {
	current := s.deps.Records.Current(ctx)
	if current == nil {
		return capability.FolderPending{}, false
	}
	held := current.At("computer.pendingEdit")
	if held == nil {
		return capability.FolderPending{}, false
	}
	return capability.FolderPending{Backend: held.Text("backend"), OperationID: held.Text("operationId"), ProfileID: held.Text("profileId"),
		WorkspaceID: held.Text("workspaceId"), RelativePath: held.Text("relativePath"), BeforeSHA256: held.Text("beforeSha256"),
		SubmittedAt: held.Text("submittedAt"), ComputerGeneration: held.Count("computerGeneration")}, true
}

// Prepare admits a preview before the desktop opens its file picker.
func (s *Service) Prepare(ctx context.Context, command PrepareCommand) (*PrepareResult, error) {
	refuse := func(code string) (*PrepareResult, error) { return &PrepareResult{Outcome: refused(code)}, nil }
	if command.Facts.Closed {
		return refuse(rules.CodeAuthority)
	}
	s.mu.lock()
	defer s.mu.unlock()
	if s.busy(command.Facts) {
		return refuse(rules.CodeInProgress)
	}
	if _, shown := s.state(ctx); !shown {
		return refuse(rules.CodeUnavailable)
	}
	w, state, code := s.verified(ctx, command.WorkspaceID)
	switch {
	case code != "":
		return refuse(code)
	case w.Access != authority.WriteAccess:
		return refuse(rules.CodeWriteApproval)
	}
	// A new edit waits until the last outcome was delivered, so that an unknown
	// result is observed instead of being buried under a retry.
	if _, held := s.pending(ctx); held {
		return refuse(rules.CodeResultPending)
	}
	if waiting := s.preview; waiting != nil {
		if !rules.Expired(waiting.until, s.deps.Now()) && waiting.generation == state.Computer.Generation {
			if waiting.WorkspaceID != w.WorkspaceID {
				return refuse(rules.CodeInProgress)
			}
			shown := waiting.Preview
			return &PrepareResult{Outcome: done(), Preview: &shown}, nil
		}
		s.preview = nil
	}
	s.choosing = &choice{workspaceID: w.WorkspaceID, root: w.Root, generation: state.Computer.Generation}
	return &PrepareResult{Outcome: done(), Root: w.Root}, nil
}

// PreviewCommand is what the file picker answered. Path is the chosen file,
// absolute, where the answer is chosen.
type PreviewCommand struct {
	WorkspaceID string
	Answer      PickAnswer
	Path        string
}

// PreviewResult is the preview that now waits.
type PreviewResult struct {
	Outcome
	Preview *Preview
}

// bound reports the folder still approved at the path and generation the file
// was asked for.
func (s *Service) bound(ctx context.Context, c choice) bool {
	state, shown := s.state(ctx)
	w := find(state, c.workspaceID)
	return shown && w != nil && state.Computer.Generation == c.generation && w.Root == c.root
}

// Preview reads the identity of the chosen file, never its text, and keeps the
// edit the owner may approve.
func (s *Service) Preview(ctx context.Context, command PreviewCommand) (*PreviewResult, error) {
	refuse := func(code string) (*PreviewResult, error) { return &PreviewResult{Outcome: refused(code)}, nil }
	s.mu.lock()
	asked := s.choosing
	s.choosing = nil
	s.mu.unlock()
	if asked == nil || asked.workspaceID != command.WorkspaceID {
		return refuse(rules.CodePreviewNotFound)
	}
	switch command.Answer {
	case PickCancelled:
		return refuse(rules.CodeFileCancelled)
	case PickChosen:
	default:
		return refuse(rules.CodeFileInvalid)
	}
	relative, inside := rules.Relative(asked.root, command.Path)
	if !inside {
		return refuse(rules.CodeFileInvalid)
	}
	next := &preview{generation: asked.generation, until: s.deps.Now().Add(rules.PreviewLifetime)}
	next.OperationID, next.WorkspaceID, next.RelativePath = s.deps.NewID(), asked.workspaceID, relative
	next.ExpiresAt = moment(next.until)
	if !s.bound(ctx, *asked) {
		return refuse(rules.CodeRootChanged)
	}
	scope := capability.FolderScope{Generation: asked.generation, WorkspaceID: asked.workspaceID, RelativePath: relative}
	waiting, stop := s.readBound(ctx)
	defer stop()
	content, err := within(ctx, waiting, s, asked.root, func(ctx context.Context) (*capability.FolderContent, error) {
		return s.deps.Browser.Snapshot(ctx, scope)
	})
	if err != nil {
		return refuse(rules.Reads.Code(disclosed(err)))
	}
	if !s.bound(ctx, *asked) || content == nil || content.WorkspaceID != asked.workspaceID || content.RelativePath != relative ||
		content.Root.Path != asked.root {
		return refuse(rules.CodeRootChanged)
	}
	next.Bytes, next.BeforeSHA256 = content.Bytes, content.SHA256
	s.mu.lock()
	defer s.mu.unlock()
	s.preview = next
	shown := next.Preview
	return &PreviewResult{Outcome: done(), Preview: &shown}, nil
}

// CancelCommand drops the waiting preview.
type CancelCommand struct{ OperationID string }

// CancelResult is its answer.
type CancelResult struct{ Outcome }

// Cancel drops exactly the named preview.
func (s *Service) Cancel(_ context.Context, command CancelCommand) (*CancelResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	if s.preview == nil || s.preview.OperationID != command.OperationID {
		return &CancelResult{refused(rules.CodePreviewNotFound)}, nil
	}
	s.preview = nil
	return &CancelResult{done()}, nil
}

// ApplyCommand is the owner's approval of the waiting preview.
type ApplyCommand struct {
	Facts            Facts
	OperationID      string
	OldText, NewText string
}

// Mutation is the outcome of an edit as the owner is shown it.
type Mutation struct {
	OperationID, WorkspaceID string
	capability.FolderWritten
	ResultRetention string
	Redelivered     bool
}

// ApplyResult is its answer.
type ApplyResult struct {
	Outcome
	Mutation *Mutation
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
		return done(), &Mutation{OperationID: offer.OperationID, WorkspaceID: offer.WorkspaceID, FolderWritten: *offer.Written,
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
