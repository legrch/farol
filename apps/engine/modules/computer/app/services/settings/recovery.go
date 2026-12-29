package settings

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// How long after a volume took no write as large as a publication, or a Stop
// restricted, it is asked again.
const roomRetry = 30 * time.Second

// covered reports that publishing saved gives back nothing that a refused write
// was to take away. The caller holds the turn.
func (s *Service) covered(saved *document.Object) bool {
	return !slices.ContainsFunc(s.asked, func(asked reduction) bool { return asked.Takes(saved) })
}

// AccessStays names the single folder whose access is still in the file.
type AccessStays struct{ Allowed, Folder string }

func (s *Service) remaining(saved *document.Object) *AccessStays {
	var stays *AccessStays
	var id string
	for _, item := range s.asked {
		if !item.Takes(saved) {
			continue
		}
		allowed, folder, label := item.Stays(saved)
		if allowed == "" || label == "" || id != "" && id != folder {
			return nil
		}
		if stays == nil || allowed == "folder" {
			stays = &AccessStays{allowed, label}
			id = folder
		}
	}
	return stays
}

// judge shows whether the document is withheld, which a write and a publication
// may have changed. What cannot be read is, where anything was refused. The
// caller holds the turn.
func (s *Service) judge() {
	current := s.current()
	withheld := len(s.asked) > 0 && (current == nil || !s.covered(s.floored(current)))
	var stays *AccessStays
	if withheld && current != nil {
		stays = s.remaining(s.floored(current))
	}
	s.mu.lock()
	defer s.mu.unlock()
	if s.withheld != withheld || !equalAccess(s.stays, stays) {
		s.stays = stays
		s.withheld = withheld
		s.mark()
	}
}

func equalAccess(a, b *AccessStays) bool {
	return a == b || a != nil && b != nil && *a == *b
}

// judged is an outcome with the state after judge.
func (s *Service) judged(outcome Outcome) Outcome {
	s.judge()
	s.mu.lock()
	defer s.mu.unlock()
	outcome.Sequence, outcome.Withheld, outcome.Served, outcome.Stays = s.sequence, s.withheld, s.served, s.stays
	return outcome
}

// inherit holds one change of the engine before this one where it still takes
// something away from the saved document. The caller holds the turn.
func (s *Service) inherit(ctx context.Context, before *document.Object, change settings.Change) {
	candidate, err := change(before)
	switch {
	case errors.Is(err, settings.FolderMissing):
		// The folder is not in the document: there is nothing to take from it.
	case errors.Is(err, settings.HostIncompatible):
		// The rule refuses it over this document, so the saved Codex stays chosen.
	case errors.Is(err, settings.AuthorityMoved):
		// It was decided over a Codex that is not the saved one any more.
	case err != nil:
		s.withhold(true)
	case settings.TakesAway(before, candidate):
		s.reduce(ctx, before, candidate)
		s.holdBack()
	}
}

type ownerKey struct{}

// ByOwner marks the context of a change the owner makes. What it takes away is
// marked on disk until it is known as saved.
func ByOwner(ctx context.Context) context.Context { return context.WithValue(ctx, ownerKey{}, true) }

func byOwner(ctx context.Context) bool { return ctx.Value(ownerKey{}) != nil }

// confirms reports a write of the owner while an approval is unpublished: it
// publishes also where it changes nothing served.
func (s *Service) confirms(ctx context.Context) bool {
	s.mu.lock()
	defer s.mu.unlock()
	return s.owed && byOwner(ctx)
}

// due is owes for a caller that holds mu.
func (s *Service) due() bool {
	return s.owed && !s.heldBack && !s.fenced && !s.quiet && !s.stopped && (s.retry.IsZero() || !s.deps.Now().Before(s.retry))
}
