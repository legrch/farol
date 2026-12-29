package host

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// ResourcesQuery asks for the execution resources, checked now.
type ResourcesQuery struct{}

// ResourcesResult names them.
type ResourcesResult struct{ Executable, Directory string }

// Resources checks and names the execution resources. The check runs outside
// the lock of the facts.
func (s *Service) Resources(ctx context.Context, _ ResourcesQuery) (*ResourcesResult, error) {
	s.mu.lock()
	told := s.held.Resources.clone()
	s.mu.unlock()
	if told == nil || s.deps.Recheck != nil && s.deps.Recheck(ctx, told.Directory, told.Executable) != nil {
		return nil, errResources
	}
	return &ResourcesResult{Executable: told.Executable, Directory: told.Directory}, nil
}

// Resources is where the running app has its execution resources, and what the
// tunnel client is given.
type Resources struct {
	// Executable runs the files of Directory.
	Executable, Directory string
	// Home and Temp are what the tunnel client is given as HOME and TMPDIR.
	Home, Temp string
	// Client is the tunnel client the app carries, nil only where a test fixture
	// chooses one.
	Client *tunnel.Executable
	// Runtime is the runtime a folder check records, empty for an offline one.
	Runtime string
}

func (r *Resources) clone() *Resources {
	copied := clone(r)
	if copied != nil {
		copied.Client = clone(copied.Client)
	}
	return copied
}

// errResources refuses a start whose executables are not told or cannot be
// checked.
var errResources = failure.New(failure.Refused, "CONNECTOR_EXECUTION_RESOURCES_UNCONFIRMED")
