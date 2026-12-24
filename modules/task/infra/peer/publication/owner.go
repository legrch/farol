package publication

import (
	"context"

	"github.com/legrch/farol/modules/task/app/ports/capability"
	"github.com/legrch/farol/modules/task/domain/task"
)

// Owners is the owner's way to the Codex of a stored task: the publication of
// this moment, under both rights whatever the launch turned on for the
// connector. So there is a way only while a current route names the folder, model
// and policy of the task; a withdrawn or expired route leaves none.
type Owners struct{ Grants Grants }

var _ capability.HandoffOwners = Owners{}

func (o Owners) Owner(ctx context.Context, binding task.Binding) (*capability.HandoffGrant, error) {
	grants := o.Grants
	grants.See, grants.Control = true, true
	// Asked first: reading the grant makes the scratch folder, which a list or a
	// stop that has no way must not leave behind.
	if !grants.Publication.Names(ctx, grants.HostID, binding) {
		return nil, task.ErrUnavailable
	}
	grant, err := grants.Current(ctx)
	if err != nil || !grant.Selection.Binding().Same(binding) || !grants.Now().Before(grant.ExpiresAt) {
		return nil, task.ErrUnavailable
	}
	return grant, nil
}
