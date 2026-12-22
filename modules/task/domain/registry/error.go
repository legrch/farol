package registry

import "errors"

// The refusals of the live tasks. A code a caller already sees keeps its
// spelling. The others have none yet: the adapter that first answers with them
// names them.
var (
	ErrCapacity   = errors.New("TASK_CAPACITY_REACHED")
	ErrDuplicate  = errors.New("LIVE_TASK_IDENTITY_DUPLICATE")
	ErrOccupied   = errors.New("LIVE_TASK_REGISTRY_NOT_EMPTY")
	ErrValue      = errors.New("live task value is not storable")
	ErrRevision   = errors.New("live task revision is exhausted")
	ErrMissing    = errors.New("TASK_NOT_FOUND")
	ErrIdle       = errors.New("TASK_NOT_RUNNING")
	ErrStale      = errors.New("live task turn was replaced")
	ErrBusy       = errors.New("AGENT_ALREADY_RUNNING")
	ErrUnresolved = errors.New("AGENT_ASSIGNMENT_OUTCOME_UNKNOWN")
)
