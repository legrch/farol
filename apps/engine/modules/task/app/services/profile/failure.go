package profile

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Failure carries a public task code. Composition uses it too, so a refusal
// keeps its code and type through every adapter.
type Failure struct{ Code string }

func (e *Failure) Error() string { return e.Code }

// Refused says that a composition failure is a plain refusal, so that nothing of
// it is left in doubt. Whoever composes over this package asks it by that name
// without importing it.
func (e *Failure) Refused() bool { return e.Code != "TASK_RUNTIME_OUTCOME_UNKNOWN" }

// RuntimeFailure is the composition refusal of a Task error.
func RuntimeFailure(err error) error {
	code := "TASK_RUNTIME_UNAVAILABLE"
	switch {
	case errors.Is(err, task.ErrInvalid):
		code = "TASK_RUNTIME_INPUT_INVALID"
	case errors.Is(err, task.ErrIdentity):
		code = "TASK_RUNTIME_IDENTITY_MISMATCH"
	case errors.Is(err, task.ErrUnknown):
		code = "TASK_RUNTIME_OUTCOME_UNKNOWN"
	case errors.Is(err, task.ErrUnsupported):
		code = "TASK_RUNTIME_CAPABILITY_UNAVAILABLE"
	}
	return &Failure{code}
}

// Refuse is the composition refusal of a public code.
func Refuse(code string) error { return &Failure{code} }
