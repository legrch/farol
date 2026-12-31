package scratch

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
)

// Selected serves the Task scratch port over one original Resource.
type Selected struct{ Resource *Resource }

var _ repo.ScratchDirectory = Selected{}

func (s Selected) Open(ctx context.Context) (repo.Scratch, error) {
	root, err := s.Resource.Open(ctx)
	return repo.Scratch{Path: root.Path, Device: root.Device, Inode: root.Inode}, err
}

// Close keeps the retention evidence with the Resource; the port carries only
// the outcome.
func (s Selected) Close(ctx context.Context, joins repo.ScratchJoins) error {
	_, err := s.Resource.Close(ctx, Joined{ClientsExited: joins.ClientsExited, CallsReturned: joins.CallsReturned})
	return err
}
