// Package task is the door of the prepared ChatGPT task for the callers of the
// module. The task and its rules are the capability's.
package task

import (
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

// errDependencies refuses a service without one of its ports.
var errDependencies = errors.New("the task service needs all its ports")

// Deps are a Service's ports; all are required.
type Deps struct {
	Prepared capabilityport.Prepared
}

// Service answers the callers of the module over the one prepared task.
type Service struct {
	parts Deps
}

// New is inert: it calls no port.
func New(parts Deps) (*Service, error) {
	if parts.Prepared == nil {
		return nil, errDependencies
	}
	return &Service{parts: parts}, nil
}
