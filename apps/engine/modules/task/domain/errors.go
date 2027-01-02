// Package domain names what the rules of Task refuse. The entities are in the
// packages below; none is imported here.
package domain

import (
	"errors"
	"fmt"
)

// ErrProxyClosed reports a close frame from the Codex proxy.
var ErrProxyClosed = errors.New("CODEX_PROXY_CLOSED")

// ErrProxyProtocol marks an invalid Codex proxy frame or reply.
var ErrProxyProtocol = errors.New("CODEX_PROXY_PROTOCOL_INVALID")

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

// CodexFailure is one closed code. Detail narrows it by another closed word: the
// check that refused a route, or the baseline check that found a Codex
// incompatible. Version is the refused one, where it was read. No path, process
// output or provider payload is in any of them.
type CodexFailure struct {
	Code    string
	Detail  string
	Version string
}

func (f *CodexFailure) Error() string {
	if f == nil {
		// codex.ProbeFailed; this package imports no entity.
		return "CODEX_HOST_PROBE_FAILED"
	}
	return f.Code
}

// TaskFailure carries a public task code as its text. Composition refuses with it
// too, so a refusal keeps its code and type through every adapter.
type TaskFailure struct {
	Code string
}

func (e *TaskFailure) Error() string { return e.Code }

// Refused says that a composition failure is a plain refusal, so that nothing of
// it is left in doubt. Whoever composes over this package asks it by that name
// without importing it.
func (e *TaskFailure) Refused() bool {
	return e.Code != "TASK_RUNTIME_OUTCOME_UNKNOWN"
}
