package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// RouteCommand approves one Task route.
type RouteCommand struct {
	Route *document.Object
	// Revision is the revision the owner approved over; nil is the current one.
	Revision *uint64
	Now      string
}

// RouteResult is its answer.
type RouteResult struct{ Outcome }

// Route saves a route once the saved model policy resolves a model for it.
func (s *Service) Route(ctx context.Context, command RouteCommand) (*RouteResult, error) {
	var revision uint64
	if held := s.current(); command.Revision != nil {
		revision = *command.Revision
	} else if held != nil {
		revision = held.Count("revision")
	}
	s.turn.lock()
	defer s.turn.unlock()
	lost := s.lost()
	outcome := s.route(ctx, command, revision)
	return &RouteResult{s.ended(ctx, lost, routing(command.Route), outcome)}, nil
}

// routing puts the route itself into the document: when it was approved, and over
// which revision, is no part of what it gives.
func routing(route *document.Object) settings.Change {
	return func(held *document.Object) (*document.Object, error) {
		return held.With("nativeHosts.taskRoute", route), nil
	}
}

// route is Route for a caller that holds the turn and captured the revision.
func (s *Service) route(ctx context.Context, command RouteCommand, revision uint64) Outcome {
	if s.lost() {
		return s.refused(codeUnavailable)
	}
	// A revision captured from a document never read back names nothing.
	recapture := command.Revision == nil && s.unread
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
	return s.commit(ctx, writing{change: settings.RecordRoute(command.Route, revision, command.Now)})
}
