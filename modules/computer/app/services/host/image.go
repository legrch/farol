package host

import (
	"context"

	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

// Resources is where the running app has what the tunnel client runs.
type Resources struct {
	// Executable runs the files of Directory.
	Executable, Directory string
	// Pinned: they are a private copy of the installed image, which is checked
	// again before each use.
	Pinned bool
}

// ErrResources refuses a start whose executables are not told or cannot be
// checked.
var ErrResources = failure.New(failure.Refused, "CONNECTOR_EXECUTION_RESOURCES_UNCONFIRMED")

// ResourcesQuery asks for what the tunnel client runs, checked now.
type ResourcesQuery struct{}

// ResourcesResult names them.
type ResourcesResult struct{ Executable, Directory string }

// Resources checks and names what the tunnel client runs. The check runs
// outside the lock of the facts.
func (s *Service) Resources(ctx context.Context, _ ResourcesQuery) (*ResourcesResult, error) {
	s.mu.lock()
	told := clone(s.held.Resources)
	s.mu.unlock()
	if told == nil {
		return nil, ErrResources
	}
	if told.Pinned && (s.deps.Image == nil || s.deps.Image.Recheck(ctx) != nil) {
		return nil, ErrResources
	}
	return &ResourcesResult{Executable: told.Executable, Directory: told.Directory}, nil
}
