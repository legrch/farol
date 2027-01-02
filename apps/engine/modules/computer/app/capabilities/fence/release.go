package fence

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

// Release lowers every phase a task raised, for the owner that ends the task.
// A record it cannot read stays.
func (s *Capability) Release(_ context.Context, taskID string) error {
	entries, err := s.files.ListEntries()
	if err != nil {
		return fence.Refused(err)
	}
	var stale []string
	for _, name := range entries.Names {
		if !fence.Recorded(name) {
			continue
		}
		if record := s.files.LoadRecord(name); record != nil && record.Task == taskID {
			stale = append(stale, name)
		}
	}
	return s.remove(stale)
}
