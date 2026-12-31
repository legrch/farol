package fence

import (
	"context"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

// Release lowers every phase a task raised, for the owner that ends the task.
// A record it cannot read stays.
func (s *Capability) Release(_ context.Context, taskID string) error {
	names, _, err := s.files.Entries()
	if err != nil {
		return domain.Refused(err)
	}
	var stale []string
	for _, name := range names {
		if !domain.Recorded(name) {
			continue
		}
		if record, ok := s.files.Load(name); ok && record.Task == taskID {
			stale = append(stale, name)
		}
	}
	return s.remove(stale)
}
