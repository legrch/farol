package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Route approves one Task route: it saves it once the saved model policy resolves
// a model for it. A nil asked is the current revision, any other the one the
// owner approved over.
func (s *Capability) Route(ctx context.Context, route *document.Object, asked *uint64, now string) Outcome {
	var revision uint64
	if held := s.current(); asked != nil {
		revision = *asked
	} else if held != nil {
		revision = held.Count("revision")
	}
	s.turn.Lock()
	defer s.turn.Unlock()
	lost := s.lost()
	outcome := s.route(ctx, route, asked, now, revision)
	return s.ended(ctx, lost, settings.Routed(route), outcome)
}

// route is Route for a caller that holds the turn and captured the revision.
func (s *Capability) route(ctx context.Context, route *document.Object, asked *uint64, now string, revision uint64) Outcome {
	if s.lost() {
		return s.refused(codeUnavailable)
	}
	// A revision captured from a document never read back names nothing.
	recapture := asked == nil && s.unread
	if !s.readable() {
		return s.refused(codeReadFailed)
	}
	current := s.current()
	if recapture && current != nil {
		revision = current.Count("revision")
	}
	switch {
	case current == nil:
		return s.refused(codeUnavailable)
	case current.Count("revision") != revision || s.deps.Models == nil || s.lost() ||
		!s.deps.Models.Ready(ctx, revision, current.Get("tasks")) || s.unmoved(current) != nil:
		return s.refused(codeInvalid)
	}
	return s.commit(ctx, writing{change: settings.RecordRoute(route, revision, now)})
}
