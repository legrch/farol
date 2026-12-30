package folder

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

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
	case rules.PickCancelled:
		return refuse(rules.CodeFileCancelled)
	case rules.PickChosen:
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

// preview is the one edit the owner may still approve.
type preview struct {
	Preview
	generation uint64
	until      time.Time
}
