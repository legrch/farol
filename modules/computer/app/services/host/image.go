package host

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

// Resources is where the running app has what the tunnel client runs.
type Resources struct {
	// Executable runs the files of Directory.
	Executable, Directory string
	// Pinned: they are a private copy of the installed image, which is checked
	// again before each use.
	Pinned bool
	// Digest is the authenticated farol.tree-digest/v2 of that copy, empty
	// where the app is not pinned. A pinned one without it is refused.
	Digest string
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
	if told.Pinned && (s.deps.Image == nil || s.deps.Image.Recheck(ctx, capability.Image{
		Directory: told.Directory, Executable: told.Executable, Digest: told.Digest}) != nil) {
		return nil, ErrResources
	}
	return &ResourcesResult{Executable: told.Executable, Directory: told.Directory}, nil
}
