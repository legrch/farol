package scratch

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
)

// Selected serves the Task read's scratch port over one original Resource.
type Selected struct{ Resource *Resource }

var _ store.SelectedDirectory = Selected{}

func (s Selected) Open(ctx context.Context) (store.SelectedScratch, error) {
	root, err := s.Resource.Open(ctx)
	return store.SelectedScratch{Path: root.Path, Device: root.Device, Inode: root.Inode}, err
}

// Close keeps the retention evidence with the Resource; the port carries only
// the outcome.
func (s Selected) Close(ctx context.Context, joins store.SelectedJoins) error {
	_, err := s.Resource.Close(ctx, Joined{OriginalClientExit: joins.OriginalClientExit, ReadHandlersDrained: joins.ReadHandlersDrained})
	return err
}
