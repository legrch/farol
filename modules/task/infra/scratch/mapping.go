package scratch

import (
	"context"

	"github.com/legrch/farol/modules/task/app/port"
)

// Selected serves the Task read's scratch port over one original Resource.
type Selected struct{ Resource *Resource }

var _ port.SelectedDirectory = Selected{}

func (s Selected) Open(ctx context.Context) (port.SelectedScratch, error) {
	root, err := s.Resource.Open(ctx)
	return port.SelectedScratch{Path: root.Path, Device: root.Device, Inode: root.Inode}, err
}

// Close keeps the retention evidence with the Resource; the port carries only
// the outcome.
func (s Selected) Close(ctx context.Context, joins port.SelectedJoins) error {
	_, err := s.Resource.Close(ctx, Joined{OriginalClientExit: joins.OriginalClientExit, ReadHandlersDrained: joins.ReadHandlersDrained})
	return err
}
