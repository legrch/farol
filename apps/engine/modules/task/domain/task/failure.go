package task

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

// failure carries a public task code as its text. Composition refuses with it
// too, so a refusal keeps its code and type through every adapter.
type failure struct{ Code string }

func (e *failure) Error() string { return e.Code }

// Refused says that a composition failure is a plain refusal, so that nothing of
// it is left in doubt. Whoever composes over this package asks it by that name
// without importing it.
func (e *failure) Refused() bool {
	return e.Code != "TASK_RUNTIME_OUTCOME_UNKNOWN"
}

// RuntimeFailure is the composition refusal of a Task error.
func RuntimeFailure(err error) error {
	code := "TASK_RUNTIME_UNAVAILABLE"
	switch {
	case errors.Is(err, domain.ErrInvalid):
		code = "TASK_RUNTIME_INPUT_INVALID"
	case errors.Is(err, domain.ErrIdentity):
		code = "TASK_RUNTIME_IDENTITY_MISMATCH"
	case errors.Is(err, domain.ErrUnknown):
		code = "TASK_RUNTIME_OUTCOME_UNKNOWN"
	case errors.Is(err, domain.ErrUnsupported):
		code = "TASK_RUNTIME_CAPABILITY_UNAVAILABLE"
	}
	return &failure{code}
}

// Refuse is the composition refusal of a public code.
func Refuse(code string) error {
	return &failure{code}
}
