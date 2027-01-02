package settings

import (
	"context"
	"errors"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Initialize reads the document, saving the default of a first run, and then
// does what settings of an older build and the end of an earlier run need before
// anything reads them. Fresh says that the launcher started a fresh session of
// this core, one that owns nothing of an earlier run.
func (s *Capability) Initialize(ctx context.Context, fresh bool) Outcome {
	defer s.enter(context.WithoutCancel(ctx))()
	out := s.initialize(ctx, fresh)
	s.claudeReady = true
	return out
}

// load reads the document, saving the default where none is and none was lost.
// submitted says the default was on its way to the file when a failure happened.
func (s *Capability) load(ctx context.Context) (loaded *document.Object, submitted bool, err error) {
	loaded, err = s.deps.Documents.LoadDocument()
	if err != nil || loaded != nil {
		return loaded, false, err
	}
	// A profile that was ever approved had a document: a default over its loss
	// would name other settings under the same authority.
	approved, err := s.deps.History.HasApproval(ctx)
	if err == nil && approved {
		err = errMissing
	}
	if err != nil {
		return nil, false, err
	}
	first, err := document.Default(s.deps.IDs.NewID())
	if err != nil {
		return nil, false, err
	}
	if submitted, err = s.deps.Documents.SaveDocument(repoport.SaveDocumentParams{
		Document: first,
		Fence:    noFence,
	}); err != nil {
		return nil, submitted, err
	}
	loaded, err = s.deps.Documents.LoadDocument()
	if err == nil && (loaded == nil || !document.Same(loaded, first)) {
		err = errReadBack
	}
	return loaded, true, err
}

// fault names why the file cannot be shown.
func fault(err error) string {
	for _, state := range []error{domain.ErrSettingsRename, domain.ErrSettingsCorrupt, domain.ErrSettingsUnsafe} {
		if errors.Is(err, state) {
			return state.Error()
		}
	}
	return codeReadFailed
}

func (s *Capability) initialize(ctx context.Context, fresh bool) Outcome {
	if s.lost() {
		return s.refused(codeReadFailed)
	}
	s.recall()
	loaded, submitted, err := s.load(ctx)
	if err != nil {
		s.mu.Lock()
		s.held, s.fault = nil, fault(err)
		s.mark()
		s.mu.Unlock()
		s.judge()
		if submitted {
			return s.unknown(fault(err))
		}
		return s.refused(fault(err))
	}
	s.mu.Lock()
	taken := s.take(settings.Floored(loaded, s.floor), loaded)
	s.mu.Unlock()
	if !taken {
		return s.refused(codeReadFailed)
	}
	s.compare()
	// The tunnel client of an earlier run ends with that run. A core that closes
	// in order ends it before it lets go of the profile's store, which this core
	// holds, and one that is killed closes the pipe of its anchor, which kills
	// the client's group at once. A write that fails leaves the unknown, and the
	// next fresh start tries again.
	if fresh && s.current() != nil {
		s.settle(ctx)
	}
	// A withdrawal is persisted like any other change, and held in memory when
	// it cannot be.
	current := s.current()
	if current != nil && settings.Withdrawable(current) {
		if outcome := s.commit(ctx, writing{change: settings.Revised}); outcome.Status != Done {
			if current = s.current(); current != nil {
				s.mu.Lock()
				if !s.fenced {
					s.held = s.invalidated(current)
				}
				s.mark()
				s.mu.Unlock()
			}
		}
	}
	return s.done()
}

// noFence is a write with nothing of the caller's to ask.
var noFence repoport.DocumentFence
