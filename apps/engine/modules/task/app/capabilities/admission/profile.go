package admission

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Profile adapts one qualified Task journal to the profile lifetime, which
// closes the journal when it ends.
type Profile struct {
	Journal repoport.ProfileAdmissions
	// Standings makes an empty cell for one owner.
	Standings clientport.AdmissionStandings
}

func (p *Profile) Owner(taskID string) (capabilityport.ProfileOwner, error) {
	owner, err := New(p.Journal, taskID, p.Standings.New())
	if err != nil {
		return nil, err
	}
	return profileOwner{owner}, nil
}

func (p *Profile) Unreadable() bool {
	return p.Journal.IsUnreadable()
}

func (p *Profile) Fenced() bool {
	return p.Journal.IsFenced()
}

func (p *Profile) List(ctx context.Context) ([]repoport.ProfileTask, error) {
	return p.Journal.ListTasks(ctx)
}

func (p *Profile) RejectUnstarted(ctx context.Context, before repoport.Snapshot) error {
	return p.Journal.RejectUnstartedTask(ctx, before)
}

func (p *Profile) Release(ctx context.Context, input repoport.ReleaseTaskParams) (uint64, error) {
	return p.Journal.ReleaseTask(ctx, input)
}

func (p *Profile) FindOperation(ctx context.Context, operationID string) (*repoport.OperationRecord, error) {
	return p.Journal.FindOperation(ctx, operationID)
}

func (p *Profile) FindTask(ctx context.Context, taskID string) (*repoport.Snapshot, error) {
	return p.Journal.FindTask(ctx, taskID)
}

func (p *Profile) Close() error {
	return p.Journal.Close()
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
