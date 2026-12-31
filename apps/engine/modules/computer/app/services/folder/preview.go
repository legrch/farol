package folder

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// PreviewCommand is what the file picker answered. Path is the chosen file,
// absolute, where the answer is chosen.
type PreviewCommand struct {
	WorkspaceID string
	Answer      rules.PickAnswer
	Path        string
}

// PreviewResult is the preview that now waits.
type PreviewResult struct {
	connector.Outcome
	Preview *rules.Preview
}

// Preview reads the identity of the chosen file, never its text, and keeps the
// edit the owner may approve.
func (s *Service) Preview(ctx context.Context, command PreviewCommand) (*PreviewResult, error) {
	refuse := func(code string) (*PreviewResult, error) {
		return &PreviewResult{Outcome: connector.Declined(code)}, nil
	}
	s.mu.lock()
	asked := s.choosing
	s.choosing = nil
	s.mu.unlock()
	if asked == nil || asked.WorkspaceID != command.WorkspaceID {
		return refuse(rules.CodePreviewNotFound)
	}
	switch command.Answer {
	case rules.PickCancelled:
		return refuse(rules.CodeFileCancelled)
	case rules.PickChosen:
	default:
		return refuse(rules.CodeFileInvalid)
	}
	relative, inside := rules.Relative(asked.Root, command.Path)
	if !inside {
		return refuse(rules.CodeFileInvalid)
	}
	next := &preview{generation: asked.Generation, until: s.deps.Now().Add(rules.PreviewLifetime)}
	next.OperationID, next.WorkspaceID, next.RelativePath = s.deps.NewID(), asked.WorkspaceID, relative
	next.ExpiresAt = settings.Moment(next.until)
	if !s.bound(ctx, *asked) {
		return refuse(rules.CodeRootChanged)
	}
	scope := capability.FolderScope{Generation: asked.Generation, WorkspaceID: asked.WorkspaceID, RelativePath: relative}
	waiting, stop := s.readBound(ctx)
	defer stop()
	var content *capability.FolderContent
	err := s.deps.Folders.Read(ctx, waiting, asked.Root, func(ctx context.Context) (failed error) {
		content, failed = s.deps.Browser.Snapshot(ctx, scope)
		return failed
	})
	if err != nil {
		return refuse(rules.Reads.Code(rules.Disclosed(err)))
	}
	if !s.bound(ctx, *asked) || content == nil || content.WorkspaceID != asked.WorkspaceID || content.RelativePath != relative ||
		content.Root.Path != asked.Root {
		return refuse(rules.CodeRootChanged)
	}
	next.Bytes, next.BeforeSHA256 = content.Bytes, content.SHA256
	s.mu.lock()
	defer s.mu.unlock()
	s.preview = next
	shown := next.Preview
	return &PreviewResult{Outcome: connector.Succeeded(), Preview: &shown}, nil
}

// preview is the one edit the owner may still approve.
type preview struct {
	rules.Preview
	generation uint64
	until      time.Time
}

// bound reports the folder still approved at the path and generation the file
// was asked for.
func (s *Service) bound(ctx context.Context, c rules.Choice) bool {
	state, shown := s.state(ctx)
	return shown && c.Holds(state.Folder(c.WorkspaceID), state.Computer.Generation)
}
