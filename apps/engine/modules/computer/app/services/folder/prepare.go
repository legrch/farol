package folder

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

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

// bound reports the folder still approved at the path and generation the file
// was asked for.
func (s *Service) bound(ctx context.Context, c choice) bool {
	state, shown := s.state(ctx)
	w := state.Folder(c.workspaceID)
	return shown && w != nil && state.Computer.Generation == c.generation && w.Root == c.root
}
