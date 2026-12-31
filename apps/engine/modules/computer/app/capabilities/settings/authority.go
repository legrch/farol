package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Changes are the changes of the document as the owner of the authority has them
// made.
type Changes struct{ Settings *Capability }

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
func (s *Capability) applying(change request.Change, also stated) func(context.Context) (connector.Recorded, error) {
	return func(ctx context.Context) (connector.Recorded, error) {
		return s.change(ctx, change, also).recorded(), nil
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
func (s *Capability) announcing(change request.Change) func(context.Context) (unmade func(refused bool) (code string)) {
	return func(ctx context.Context) func(bool) string {
		// What cannot be marked is said by the change, or by what takes it back.
		s.Announce(ctx, change)
		return func(refused bool) string {
			return s.Retract(ctx, !refused)
		}
	}
}

// SaveRoute saves the Task route.
func (c Changes) SaveRoute(ctx context.Context, route *document.Object, revision uint64, now string) (connector.Recorded, error) {
	saved := c.Settings.Route(ctx, route, &revision, now)
	return saved.recorded(), nil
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
func (s *Capability) leaves(ctx context.Context, decided settings.Change) bool {
	shown := s.Snapshot(ctx)
	if shown.Document == nil || shown.Unread {
		return false
	}
	return settings.Leaves(shown.Document, decided)
}
