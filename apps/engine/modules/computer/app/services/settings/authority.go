package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Changes are the changes of the document as the owner of the authority has them
// made.
type Changes struct{ Settings *Service }

var _ capability.AuthorityChanges = Changes{}

// Applied reads one change.
func (c Changes) Applied(change authority.Change) (func(context.Context) (connector.Recorded, error), error) {
	owned, err := request.Owned(change, c.Settings.deps.BuildID)
	if err != nil {
		return nil, err
	}
	return c.Settings.applying(owned, stated{}), nil
}

// applying makes one change and answers it as its owner is told.
func (s *Service) applying(change request.Change, also stated) func(context.Context) (connector.Recorded, error) {
	return func(ctx context.Context) (connector.Recorded, error) {
		result, err := s.change(ctx, change, also)
		if err != nil {
			return connector.Recorded{}, err
		}
		return connector.Recorded{Status: recorded[result.Status], Code: result.Code, Document: result.Document,
			SourceChanged: result.SourceChanged}, nil
	}
}

// Announced announces one change and takes it back.
func (c Changes) Announced(change authority.Change) func(context.Context) (unmade func(refused bool) (code string)) {
	owned, err := request.Owned(change, c.Settings.deps.BuildID)
	if err != nil {
		return func(context.Context) func(bool) string { return func(bool) string { return "" } }
	}
	return c.Settings.announcing(owned)
}

// announcing announces what was decided and takes it back.
func (s *Service) announcing(change request.Change) func(context.Context) (unmade func(refused bool) (code string)) {
	return func(ctx context.Context) func(bool) string {
		// What cannot be marked is said by the change, or by what takes it back.
		_, _ = s.Announce(ctx, AnnounceCommand(change))
		return func(refused bool) string {
			result, err := s.Retract(ctx, RetractCommand{Unknown: !refused})
			if err != nil {
				return ""
			}
			return result.Code
		}
	}
}

// SaveRoute saves the Task route.
func (c Changes) SaveRoute(ctx context.Context, route *document.Object, revision uint64, now string) (connector.Recorded, error) {
	saved, err := c.Settings.Route(ctx, RouteCommand{Route: route, Revision: &revision, Now: now})
	if err != nil {
		return connector.Recorded{}, err
	}
	return connector.Recorded{Status: recorded[saved.Status], Code: saved.Code, Document: saved.Document}, nil
}

// ForgetRoute forgets the Task route.
func (c Changes) ForgetRoute(ctx context.Context) (connector.Recorded, error) {
	return c.Settings.applying(request.RouteForgotten(), stated{})(ctx)
}

// AnnouncedRoute announces a route or its removal and takes it back.
func (c Changes) AnnouncedRoute(route *document.Object) func(context.Context) (unmade func(refused bool) (code string)) {
	change := settings.Change(settings.ClearRoute)
	if route != nil {
		change = settings.Routed(route)
	}
	return c.Settings.announcing(request.Change{Edit: change})
}

// ByOwner is the mark of the owner's write.
func (Changes) ByOwner(ctx context.Context) context.Context { return asOwner(ctx) }

// leaves reports a change that leaves the shown document as it is. Where the file
// may hold another one nobody can say so.
func (s *Service) leaves(ctx context.Context, decided settings.Change) bool {
	shown, err := s.Snapshot(ctx, SnapshotQuery{})
	if err != nil || shown.Document == nil || shown.Unread {
		return false
	}
	return settings.Leaves(shown.Document, decided)
}

// Authorities is the document's owner as a change of the authority uses it.
type Authorities struct{ Settings *Service }

var _ capability.AuthorityRecords = Authorities{}

// Current is the document the owner shows, nil where it shows none.
func (a Authorities) Current(ctx context.Context) *document.Object {
	return presented(ctx, a.Settings)
}

// Missed counts the refused command as the owner's change it would have been.
func (a Authorities) Missed(ctx context.Context) {
	// Miss answers no error: it holds what it cannot compare.
	_, _ = a.Settings.Miss(asOwner(ctx), MissCommand{})
}

// Stop is the owner's stop turn under the publication of an owner's stop over
// the selected revision.
func (a Authorities) Stop(ctx context.Context, stopped capability.StoppedPublication) (connector.Recorded, journal.StopSettingsReceipt) {
	revision := stopped.Selection.ExpectedRevision
	at := stamp(stopped.At)
	writer := StopWriter{
		Settings: a.Settings, Admit: stopped.Admit, Current: stopped.Current,
		Rule: settings.Recorded(func(s connector.Settings) (connector.Delta, error) {
			return connector.PublishStop(s, connector.Stop{Purpose: connector.StopRequested, Revision: &revision}, at)
		}),
	}
	result, err := writer.Stop(ctx, StopCommand{Selection: stopped.Selection})
	if err != nil {
		return unanswered, journal.StopSettingsReceipt{}
	}
	return said(result.Outcome), result.Receipt
}
