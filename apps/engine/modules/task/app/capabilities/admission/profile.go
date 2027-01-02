package admission

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Profile adapts one qualified Task journal to the profile lifetime. Retire
// releases it; a nil Retire leaves nothing to release.
type Profile struct {
	Journal repoport.AdmissionJournal
	Retire  func() error
	// NewStanding makes an empty cell for one owner.
	NewStanding func() clientport.AdmissionStanding
}

func (p *Profile) Owner(taskID string) (capabilityport.ProfileOwner, error) {
	if p.NewStanding == nil {
		return nil, domain.ErrUnavailable
	}
	owner, err := New(p.Journal, taskID, p.NewStanding())
	if err != nil {
		return nil, err
	}
	return profileOwner{owner}, nil
}

func (p *Profile) Unreadable() bool {
	return p.Journal.Unreadable()
}

func (p *Profile) Fenced() bool {
	return p.Journal.Fenced()
}

func (p *Profile) List(ctx context.Context) ([]repoport.ProfileTask, error) {
	return p.Journal.List(ctx)
}

func (p *Profile) RejectUnstarted(ctx context.Context, before repoport.Snapshot) error {
	return p.Journal.RejectUnstarted(ctx, before)
}

func (p *Profile) Release(ctx context.Context, owner string, target task.Release, at uint64) (uint64, error) {
	return p.Journal.Release(ctx, repoport.ReleaseParams{
		Owner:  owner,
		Target: target,
		At:     at,
	})
}

func (p *Profile) Lookup(ctx context.Context, operationID string) (*repoport.OperationRecord, error) {
	return p.Journal.Lookup(ctx, operationID)
}

func (p *Profile) Read(ctx context.Context, taskID string) (*repoport.Snapshot, error) {
	return p.Journal.Read(ctx, taskID)
}

func (p *Profile) Close() error {
	if p.Retire == nil {
		return nil
	}
	return p.Retire()
}

// profileOwner is comparable, so its identity is that of the original Owner.
type profileOwner struct {
	owner *Capability
}

func (o profileOwner) Select(b task.CurrentBinding) (capabilityport.SelectedJournal, error) {
	route, err := o.owner.Select(b)
	if err != nil {
		return nil, err
	}
	return route, nil
}
