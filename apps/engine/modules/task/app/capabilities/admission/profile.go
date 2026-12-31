package admission

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Profile adapts one qualified Task journal to the profile lifetime. Retire
// releases it; a nil Retire leaves nothing to release.
type Profile struct {
	Journal repo.AdmissionJournal
	Retire  func() error
	// NewStanding makes an empty cell for one owner.
	NewStanding func() client.AdmissionStanding
}

func (p *Profile) Owner(taskID string) (capability.ProfileOwner, error) {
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

func (p *Profile) List(ctx context.Context) ([]repo.ProfileTask, error) {
	return p.Journal.List(ctx)
}

func (p *Profile) RejectUnstarted(ctx context.Context, before repo.Snapshot) error {
	return p.Journal.RejectUnstarted(ctx, before)
}

func (p *Profile) Release(ctx context.Context, owner string, target task.Release, at uint64) (uint64, error) {
	return p.Journal.Release(ctx, repo.ReleaseParams{Owner: owner, Target: target, At: at})
}

func (p *Profile) Lookup(ctx context.Context, operationID string) (*repo.OperationRecord, error) {
	return p.Journal.Lookup(ctx, operationID)
}

func (p *Profile) Read(ctx context.Context, taskID string) (*repo.Snapshot, error) {
	return p.Journal.Read(ctx, taskID)
}

func (p *Profile) Close() error {
	if p.Retire == nil {
		return nil
	}
	return p.Retire()
}

// profileOwner is comparable, so its identity is that of the original Owner.
type profileOwner struct{ owner *Capability }

func (o profileOwner) Select(b task.CurrentBinding) (capability.SelectedJournal, error) {
	route, err := o.owner.Select(b)
	if err != nil {
		return nil, err
	}
	return route, nil
}
