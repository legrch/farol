package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	taskdomain "github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Profile adapts one qualified Task journal to the profile lifetime. Retire
// releases it; a nil Retire leaves nothing to release.
type Profile struct {
	Journal repo.AdmissionJournal
	Retire  func() error
}

func (p *Profile) Owner(taskID string) (repo.ProfileOwner, error) {
	owner, err := New(p.Journal, taskID)
	if err != nil {
		return nil, err
	}
	return profileOwner{owner}, nil
}

func (p *Profile) Unreadable() bool { return p.Journal.Unreadable() }

// List needs a journal that can name its tasks, as the filesystem one can.
func (p *Profile) List(ctx context.Context) ([]repo.ProfileTask, error) {
	journal, ok := p.Journal.(interface {
		List(context.Context) ([]repo.ProfileTask, error)
	})
	if !ok {
		return nil, taskdomain.ErrUnavailable
	}
	return journal.List(ctx)
}

func (p *Profile) Lookup(ctx context.Context, operationID string) (*repo.Operation, error) {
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
type profileOwner struct{ owner *Owner }

func (o profileOwner) Select(b taskdomain.CurrentBinding) (repo.SelectedJournal, error) {
	route, err := o.owner.Select(b)
	if err != nil {
		return nil, err
	}
	return route, nil
}

// ProfileRoute returns the concrete original behind a retained route.
func ProfileRoute(route repo.SelectedJournal) *Route {
	original, _ := route.(*Route)
	return original
}
