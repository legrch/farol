package settings

import (
	"context"
	"errors"

	"github.com/legrch/farol/modules/computer/domain/document"
	"github.com/legrch/farol/modules/computer/domain/settings"
)

// InitializeCommand loads the document.
type InitializeCommand struct{}

// InitializeResult is its answer.
type InitializeResult struct{ Outcome }

// Initialize reads the document, saving the default of a first run, and then
// does what settings of an older build need before anything reads them.
func (s *Service) Initialize(ctx context.Context, _ InitializeCommand) (*InitializeResult, error) {
	s.turn.lock()
	defer s.turn.unlock()
	return &InitializeResult{s.initialize(ctx)}, nil
}

func (s *Service) load() (*document.Object, error) {
	loaded, err := s.deps.Documents.Load()
	if err != nil || loaded != nil {
		return loaded, err
	}
	first, err := document.Default(s.deps.NewID())
	if err != nil {
		return nil, err
	}
	if _, err := s.deps.Documents.Save(first, noFence); err != nil {
		return nil, err
	}
	if loaded, err = s.deps.Documents.Load(); err == nil && loaded == nil {
		err = errReadBack
	}
	return loaded, err
}

// fault names why the file cannot be shown.
func fault(err error) string {
	for _, state := range []error{settings.RenameRequired, settings.Corrupt, settings.Unsafe} {
		if errors.Is(err, state) {
			return state.Error()
		}
	}
	return codeReadFailed
}

func (s *Service) initialize(ctx context.Context) Outcome {
	if s.lost() {
		return s.refused(codeReadFailed)
	}
	loaded, err := s.load()
	if err != nil {
		s.mu.lock()
		s.held, s.fault = nil, fault(err)
		s.mu.unlock()
		return s.refused(fault(err))
	}
	if !s.adopt(s.floored(loaded)) {
		return s.refused(codeReadFailed)
	}
	// Older builds used one flag for an external Send and a credential write;
	// only the exact pending-app record can be separated.
	if settings.Separable(s.current()) {
		if outcome := s.commit(ctx, writing{change: settings.Separate}); outcome.Status != Done {
			return outcome
		}
	}
	// A withdrawal is persisted like any other change, and held in memory when
	// it cannot be.
	current := s.current()
	if current != nil && settings.Withdrawable(current) {
		if outcome := s.commit(ctx, writing{change: settings.Revised}); outcome.Status != Done {
			if current = s.current(); current != nil {
				withdrawn := settings.Withdrawn(current)
				s.mu.lock()
				s.floor = settings.Floor(current, withdrawn, s.floor)
				if !s.fenced {
					s.held = settings.Floored(withdrawn, s.floor)
				}
				s.mu.unlock()
			}
		}
	}
	return s.done()
}
