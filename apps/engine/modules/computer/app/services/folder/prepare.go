package folder

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// PrepareCommand asks to preview an edit in one folder.
type PrepareCommand struct {
	Facts       folder.Facts
	WorkspaceID string
}

// PrepareResult is the preview that already waits, or the folder whose file the
// desktop has to choose.
type PrepareResult struct {
	connector.Outcome
	Preview *folder.Preview
	Root    string
}

// Prepare admits a preview before the desktop opens its file picker.
func (s *Service) Prepare(ctx context.Context, command PrepareCommand) (*PrepareResult, error) {
	refuse := func(code string) (*PrepareResult, error) {
		return &PrepareResult{Outcome: connector.Declined(code)}, nil
	}
	if command.Facts.Closed {
		return refuse(folder.CodeAuthority)
	}
	s.mu.lock()
	defer s.mu.unlock()
	if s.busy(command.Facts) {
		return refuse(folder.CodeInProgress)
	}
	if _, shown := s.state(ctx); !shown {
		return refuse(folder.CodeUnavailable)
	}
	w, state, code := s.verified(ctx, command.WorkspaceID)
	switch {
	case code != "":
		return refuse(code)
	case w.Access != authority.WriteAccess:
		return refuse(folder.CodeWriteApproval)
	}
	// A new edit waits until the last outcome was delivered, so that an unknown
	// result is observed instead of being buried under a retry.
	if _, held := s.pending(ctx); held {
		return refuse(folder.CodeResultPending)
	}
	if waiting := s.preview; waiting != nil {
		if !folder.Expired(waiting.until, s.deps.Now()) && waiting.generation == state.Computer.Generation {
			if waiting.WorkspaceID != w.WorkspaceID {
				return refuse(folder.CodeInProgress)
			}
			shown := waiting.Preview
			return &PrepareResult{Outcome: connector.Succeeded(), Preview: &shown}, nil
		}
		s.preview = nil
	}
	s.choosing = &folder.Choice{WorkspaceID: w.WorkspaceID, Root: w.Root, Generation: state.Computer.Generation}
	return &PrepareResult{Outcome: connector.Succeeded(), Root: w.Root}, nil
}
