package scratch

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
)

// Selected serves the Task scratch port over one original Resource.
type Selected struct {
	Resource *Repo
}

var _ repoport.ScratchDirectory = Selected{}

func (s Selected) OpenScratch(ctx context.Context) (repoport.Scratch, error) {
	root, err := s.Resource.Open(ctx)
	return repoport.Scratch{
		Path:   root.Path,
		Device: root.Device,
		Inode:  root.Inode,
	}, err
}

// CloseScratch keeps the retention evidence with the Resource; the port carries only
// the outcome.
func (s Selected) CloseScratch(ctx context.Context, joins repoport.ScratchJoins) error {
	_, err := s.Resource.Close(ctx, Joined{
		ClientsExited: joins.ClientsExited,
		CallsReturned: joins.CallsReturned,
	})
	return err
}
