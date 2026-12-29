package fence

import (
	"context"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

type ReleaseCommand struct{ TaskID string }

type ReleaseResult struct{}

// Release lowers every phase a task raised, for the owner that ends the task.
// A record it cannot read stays.
func (s *Service) Release(_ context.Context, cmd ReleaseCommand) (*ReleaseResult, error) {
	names, _, err := s.files.Entries()
	if err != nil {
		return nil, domain.Refused(err)
	}
	var stale []string
	for _, name := range names {
		if !domain.Recorded(name) {
			continue
		}
		if record, ok := s.files.Load(name); ok && record.Task == cmd.TaskID {
			stale = append(stale, name)
		}
	}
	if err := s.remove(stale); err != nil {
		return nil, err
	}
	return &ReleaseResult{}, nil
}

// remove unlinks entries and makes the removals durable.
func (s *Service) remove(names []string) error {
	removed := false
	for _, name := range names {
		gone, err := s.files.Remove(name)
		removed = removed || gone
		if err != nil {
			return changed(err, removed)
		}
	}
	if removed {
		return domain.Doubtful(s.files.Sync())
	}
	return nil
}
