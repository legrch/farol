// Package task is the door of the prepared ChatGPT task for the callers of the
// module. The task and its rules are the capability's.
package task

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

// errDependencies refuses a service without one of its ports.
var errDependencies = errors.New("the task service needs all its ports")

// Dependencies are a Service's ports; all are required.
type Dependencies struct {
	Prepared capability.Prepared
}

// Service answers the callers of the module over the one prepared task.
type Service struct {
	parts Dependencies
}

// New is inert: it calls no port.
func New(parts Dependencies) (*Service, error) {
	if parts.Prepared == nil {
		return nil, errDependencies
	}
	return &Service{parts: parts}, nil
}
