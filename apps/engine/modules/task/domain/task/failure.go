package task

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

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
	return &domain.TaskFailure{Code: code}
}

// Refuse is the composition refusal of a public code.
func Refuse(code string) error {
	return &domain.TaskFailure{Code: code}
}
