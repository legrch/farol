// Package domain names what the rules of Task refuse. The entities are in the
// packages below; none is imported here.
package domain

import (
	"errors"
	"fmt"
)

// The refusals of a task.
var (
	ErrInvalid     = errors.New("TASK_INVALID")
	ErrConflict    = errors.New("TASK_OPERATION_CONFLICT")
	ErrUnavailable = errors.New("TASK_UNAVAILABLE")
	// ErrFull refuses an intent that the journal has no room for: nothing was stored
	// or sent. It is told as ErrUnavailable.
	ErrFull = fmt.Errorf("the task journal has no room: %w", ErrUnavailable)
	// ErrBusy refuses a second worker in a folder that a task occupies, or in one
	// inside or around it.
	ErrBusy        = errors.New("TASK_PROJECT_BUSY")
	ErrUnsupported = errors.New("TASK_CAPABILITY_UNAVAILABLE")
	ErrUnknown     = errors.New("TASK_OUTCOME_UNKNOWN")
	ErrNotFound    = errors.New("TASK_NOT_FOUND")
	ErrState       = errors.New("TASK_STATE_REFUSED")
	ErrIdentity    = errors.New("TASK_IDENTITY_MISMATCH")
	// ErrRevision refuses a create for another revision than the folder is at.
	ErrRevision = errors.New("TASK_REVISION_CHANGED")
	// ErrDispatch refuses a change of another turn than the task is at.
	ErrDispatch = errors.New("TASK_DISPATCH_CHANGED")
	// ErrAgentProject refuses a folder that is no repository an agent may work in,
	// ErrAgentModel a policy or a model list that names no model for one.
	ErrAgentProject = errors.New("TASK_AGENT_PROJECT_UNAVAILABLE")
	ErrAgentModel   = errors.New("TASK_AGENT_MODEL_UNAVAILABLE")
	// ErrProjectChanged refuses a create for a project that is not listed any more.
	ErrProjectChanged = errors.New("TASK_AGENT_PROJECT_CHANGED")
	// ErrFullAccess refuses agent work without full command access, ErrAgentWorkspace
	// where no approved folder is fit for it.
	ErrFullAccess     = errors.New("TASK_FULL_ACCESS_REQUIRED")
	ErrAgentWorkspace = errors.New("TASK_AGENT_WORKSPACE_UNAVAILABLE")
)

// The refusals of a change of the Codex configuration.
var (
	ErrConfigMalformed = errors.New("MODEL_CONFIG_MALFORMED")
	ErrConfigChanged   = errors.New("config changed since read")
	ErrConfigLink      = errors.New("MODEL_CONFIG_SYMLINK")
)
